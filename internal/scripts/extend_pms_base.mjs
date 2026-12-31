// Adds the Jira-like fields and tables to the PMS base (Projects, Tasks, Issues, Comments), with the
// Base management API. It only adds: nothing is renamed, changed or deleted. What exists already is skipped,
// so it can be run again after an error.
//
// Before you run it:
// 1. In the PMS base, open Developer > Overview and turn on Base management API.
// 2. Make a secret key with "Can change tables and fields".
//
// Run it with Node 18 or later. Without --apply it only shows what it would add.
//
//   PowerShell:  $env:SERENIBASE_SECRET_KEY = "sk_live_..."
//   Bash:        export SERENIBASE_SECRET_KEY=sk_live_...
//
//   node internal/scripts/extend_pms_base.mjs
//   node internal/scripts/extend_pms_base.mjs --apply
//
// With --apply it also saves every table and field of the base with its ID to pms_base_schema.txt, in the folder
// you run it from. Run it again at any time to write that file again.

import { randomUUID } from 'node:crypto'
import { writeFile } from 'node:fs/promises'
import { resolve } from 'node:path'

const BASE_URL = (process.env.SERENIBASE_URL || 'http://localhost:8080/api/v1/bs_xgl7wgbzzp').replace(/\/+$/, '')
const KEY = process.env.SERENIBASE_SECRET_KEY || ''
const APPLY = process.argv.includes('--apply')
const SCHEMA_FILE = resolve('pms_base_schema.txt')

// ---- What to add ----

const COLORS = ['#93c5fd', '#6ee7b7', '#fcd34d', '#fca5a5', '#c4b5fd', '#f9a8d4']
const options = (names) => names.map((option, i) => ({ option, color: COLORS[i % COLORS.length] }))

const field = (title, uidt, meta) => ({ title, uidt, ...(meta && { meta }) })
const text = (title) => field(title, 'text')
const longText = (title) => field(title, 'longText')
const date = (title) => field(title, 'date')
const dateTime = (title) => field(title, 'datetime')
const duration = (title) => field(title, 'duration', { durationFormat: 'h:mm' }) // the API takes whole minutes
const decimal = (title, precision) => field(title, 'decimal', { precision })
const appUser = (title) => field(title, 'user', { userSource: 'app', allowMultiple: false })
// Existing records get the default too
const select = (title, names, byDefault) => field(title, 'select', { options: options(names), default: byDefault })
const multiSelect = (title, names) => field(title, 'multiSelect', { options: options(names) })

const NEW_TABLES = [
  { name: 'Members', columns: [text('Name'), text('Job title'), appUser('Account')] },
  {
    name: 'Sprints',
    columns: [text('Name'), longText('Goal'), date('Start date'), date('End date'),
      select('Status', ['Planned', 'Active', 'Completed'], 'Planned')],
  },
  { name: 'Work logs', columns: [text('Note'), date('Date'), duration('Time spent')] },
  { name: 'Activity', columns: [text('Field'), longText('Old value'), longText('New value')] },
]

const NEW_FIELDS = {
  Projects: [text('Key'), appUser('Lead')],
  Tasks: [
    text('Task key'),
    select('Type', ['Epic', 'Story', 'Task', 'Bug', 'Sub-task'], 'Task'),
    appUser('Assignee'),
    appUser('Reporter'),
    decimal('Story points', '1.0'),
    decimal('Rank', '1.000000'), // the order in the backlog: a moved task gets a number between its neighbours
    duration('Estimate'),
    multiSelect('Labels', ['Frontend', 'Backend', 'Design', 'Testing']),
    date('Start date'),
    dateTime('Completed at'),
  ],
  Issues: [appUser('Assignee')],
}

// One record of `one` has many of `many`. The field is made on `one`, and SereniBase adds the other side.
const HAS_MANY = [
  { one: 'Projects', field: 'Sprints', many: 'Sprints', otherField: 'Project' },
  { one: 'Sprints', field: 'Tasks', many: 'Tasks', otherField: 'Sprint' },
  { one: 'Tasks', field: 'Work logs', many: 'Work logs', otherField: 'Task' },
  { one: 'Tasks', field: 'Activity', many: 'Activity', otherField: 'Task' },
]

// Links from Tasks to Tasks have one field, on the task that has the parent or is blocked. Parent holds a list
// too: a "has many" link would sit on the parent, and then only the parent's owner could add a sub-task.
const SELF_LINKS = [
  { table: 'Tasks', field: 'Parent' },
  { table: 'Tasks', field: 'Blocked by' },
]

// How the API names the types when it lists a table's fields
const API_TYPES = {
  text: 'text', longText: 'long_text', date: 'date', datetime: 'date_time', duration: 'duration',
  decimal: 'decimal', user: 'user', select: 'single_select', multiSelect: 'multi_select', links: 'links',
}

// ---- API ----

class Stop extends Error {}

const sleep = (seconds) => new Promise((done) => setTimeout(done, seconds * 1000))

async function api(method, path, body) {
  // The same key on every try, so a repeated request never adds something twice
  const headers = { 'X-Api-Key': KEY, ...(body && { 'Content-Type': 'application/json', 'Idempotency-Key': randomUUID() }) }
  for (let attempt = 1; ; attempt++) {
    let res
    try {
      res = await fetch(BASE_URL + path, { method, headers, body: body && JSON.stringify(body) })
    } catch (e) {
      throw new Stop(`Can't reach ${BASE_URL}: ${e.cause?.message || e.message}`)
    }
    const answer = await res.json().catch(() => null)
    if (res.ok && answer) return answer.data
    if ((res.status === 429 || res.status === 503) && attempt < 4) {
      await sleep(Math.min(Number(res.headers.get('Retry-After')) || 5, 60))
      continue
    }
    const error = answer?.error
    const details = (error?.details || []).map((d) => `\n    ${[d.field, d.issue].filter(Boolean).join(': ')}`).join('')
    throw new Stop(`${method} ${path} answered ${res.status} ${error?.code || ''}: ${error?.message || 'no message'}${details}` +
      (answer?.meta?.request_id ? `\n    request ${answer.meta.request_id}` : ''))
  }
}

// The tables this script uses, with their fields. The list of tables has only names, so each one is read.
async function readTables() {
  const used = new Set(['Projects', 'Tasks', 'Issues', 'Comments', ...NEW_TABLES.map((t) => t.name)])
  const tables = []
  for (const { id, name } of await api('GET', '/tables')) {
    if (used.has(name)) tables.push(await api('GET', `/tables/${id}`))
  }
  return tables
}

// Saves all tables of the base, also those this script doesn't use, as GET /tables/{table} returns them
async function saveSchema() {
  const data = []
  for (const { id } of await api('GET', '/tables')) data.push(await api('GET', `/tables/${id}`))
  try {
    await writeFile(SCHEMA_FILE, JSON.stringify({ data }, null, 2) + '\n')
  } catch (e) {
    throw new Stop(`The base is ready, but the schema file could not be saved: ${e.message}`)
  }
  console.log(`\nSaved ${data.length} tables with their fields and IDs to ${SCHEMA_FILE}`)
}

// ---- Compare the base with the lists above ----

function plan(tables) {
  const byName = new Map(tables.map((t) => [t.name, t]))
  const fieldOf = (table, name) => byName.get(table)?.fields.find((f) => f.name === name)
  const steps = []
  const problems = []
  const existing = [] // user fields that are there already: who they accept is checked later

  for (const name of ['Projects', 'Tasks', 'Issues', 'Comments']) {
    if (!byName.has(name)) problems.push(`The table ${name} is missing. Is this the PMS base?`)
  }

  const addFields = (table, columns) => {
    for (const column of columns) {
      const found = fieldOf(table, column.title)
      if (!found) steps.push({ kind: 'field', table, column })
      else if (found.type !== API_TYPES[column.uidt]) {
        problems.push(`${table}.${column.title} exists as ${found.type}, not ${API_TYPES[column.uidt]}. Rename or delete it first.`)
      } else if (column.uidt === 'user') existing.push({ table, title: column.title })
    }
  }

  for (const table of NEW_TABLES) {
    if (byName.has(table.name)) addFields(table.name, table.columns)
    else steps.push({ kind: 'table', table })
  }
  for (const [table, columns] of Object.entries(NEW_FIELDS)) addFields(table, columns)

  // A link field that is there must point at the right table
  const linkState = (table, name, target) => {
    const found = fieldOf(table, name)
    if (!found) return 'missing'
    return found.type === 'links' && found.linked_table_id === byName.get(target)?.id ? 'ok' : 'other'
  }
  for (const link of HAS_MANY) {
    const here = linkState(link.one, link.field, link.many)
    const there = linkState(link.many, link.otherField, link.one)
    if (here === 'missing' && there === 'missing') steps.push({ kind: 'link', link })
    else if (here !== 'ok' || there !== 'ok' || !fieldOf(link.one, link.field).multiple || fieldOf(link.many, link.otherField).multiple) {
      problems.push(`${link.one}.${link.field} and ${link.many}.${link.otherField} must both be free, or be one link with many ${link.many} for one of ${link.one}.`)
    }
  }
  for (const link of SELF_LINKS) {
    const state = linkState(link.table, link.field, link.table)
    if (state === 'missing') steps.push({ kind: 'self', link })
    else if (state === 'other' || !fieldOf(link.table, link.field).multiple) {
      problems.push(`${link.table}.${link.field} exists, but isn't a link to many ${link.table}.`)
    }
  }
  return { steps, problems, existing }
}

function describe(step) {
  switch (step.kind) {
    case 'table': return `table  ${step.table.name} (${step.table.columns.map((c) => c.title).join(', ')})`
    case 'field': return `field  ${step.table}.${step.column.title} (${API_TYPES[step.column.uidt]})`
    case 'link': return `link   ${step.link.one}.${step.link.field} <-> ${step.link.many}.${step.link.otherField}`
    default: return `link   ${step.link.table}.${step.link.field} -> ${step.link.table}`
  }
}

async function run(step, ids) {
  const addColumn = (table, column) => api('POST', `/tables/${ids.get(table)}/columns`, column)
  switch (step.kind) {
    case 'table': {
      const made = await api('POST', '/tables', step.table)
      ids.set(step.table.name, made.id)
      return
    }
    case 'field':
      return addColumn(step.table, step.column)
    case 'link':
      return addColumn(step.link.one, field(step.link.field, 'links', {
        relation: { with: ids.get(step.link.many), type: 'has-many', inverse_title: step.link.otherField },
      }))
    default:
      return addColumn(step.link.table, field(step.link.field, 'links', {
        relation: { with: ids.get(step.link.table), type: 'many-to-many' },
      }))
  }
}

async function warnAboutUserFields(existing) {
  for (const { table, title } of existing) {
    const { columns } = await api('GET', `/tables/${encodeURIComponent(table)}/columns`)
    const source = columns.find((c) => c.name === title)?.meta?.userSource
    if (source !== 'app' && source !== 'both') {
      console.log(`Note: ${table}.${title} doesn't accept app users. Change that in the field's settings.`)
    }
  }
}

async function main() {
  if (!KEY.startsWith('sk_')) throw new Stop('Set SERENIBASE_SECRET_KEY to a secret key (sk_...) of this base.')
  const tables = await readTables()
  const { steps, problems, existing } = plan(tables)
  if (problems.length) throw new Stop(`Nothing was changed.\n  - ${problems.join('\n  - ')}`)
  await warnAboutUserFields(existing)
  if (!steps.length) {
    console.log('Everything is there already. Nothing to add.')
    if (APPLY) await saveSchema()
    return
  }

  if (!APPLY) {
    console.log(`Would add to ${BASE_URL}:\n`)
    for (const step of steps) console.log(`  ${describe(step)}`)
    return console.log(`\n${steps.length} steps. Nothing was changed. Run again with --apply to add them.`)
  }

  const ids = new Map(tables.map((t) => [t.name, t.id]))
  for (const [i, step] of steps.entries()) {
    try {
      await run(step, ids)
    } catch (e) {
      if (e instanceof Stop) e.message = `Stopped at: ${describe(step)}\n${e.message}\n${i} of ${steps.length} steps are done. Fix this and run it again: it continues where it stopped.`
      throw e
    }
    console.log(`  added ${describe(step)}`)
  }

  const left = plan(await readTables())
  if (left.steps.length || left.problems.length) {
    throw new Stop(`Added, but the check found differences:\n  - ${[...left.steps.map(describe), ...left.problems].join('\n  - ')}`)
  }
  console.log(`\nDone: ${steps.length} steps, checked.

Now set these in Developer > Roles & rules (this API can't change rules), as Read / Write:

  Table       admin       manager     resource
  Members     All / All   All / None  All / None
  Sprints     All / All   All / All   All / None
  Work logs   All / All   All / All   All / Own
  Activity    All / None  All / None  All / None`)
  await saveSchema()
}

main().catch((e) => {
  console.error(e instanceof Stop ? e.message : e)
  process.exitCode = 1
})
