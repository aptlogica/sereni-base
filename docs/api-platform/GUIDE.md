# SereniBase guide for app builders

<!-- Made from the in-app guide by base-ui/scripts/export-guide.mjs. Change the guide there, not here. -->

The same guide is in the app under **Developer > Documentation**, with the address and key of your own base filled in. The reference of all requests is in [README.md](README.md).

## Contents

- [Start here](#guide-start)
- [Your first app](#guide-first-app)
- [Email links](#guide-email-links)
- [Which key do I use?](#guide-which-key)
- [Do I need my own backend?](#guide-need-backend)
- [Login and staying signed in](#guide-stay-signed-in)
- [Roles and rules: four examples](#guide-role-examples)
- [Lists, search and paging](#guide-lists)
- [Go live](#guide-go-live)
- [Files](#guide-files)
- [Overview](#guide-overview)
- [API keys](#guide-keys)
- [Login settings](#guide-login)
- [Roles & rules](#guide-rules)
- [App users](#guide-users)
- [Test as user](#guide-test)
- [Logs & usage](#guide-logs)
- [Storage API](#guide-storage)
- [Connect a frontend](#guide-frontend)
- [Connect a backend](#guide-backend)
- [Fix a problem](#guide-fix)
- [Words explained](#guide-words)

<a id="guide-start"></a>

## Start here

The Developer section lets other apps use the data in this base: a website, a mobile app or another system. The connection between them is called an **API**. You choose who gets in and what they may do.

### When you need it

- You want a website or mobile app to show or save data in this base.
- You want another system, such as billing software, to exchange data with this base.
- If you only work in SereniBase itself, you don’t need this section.

| Think of your base as an office building | In SereniBase |
| --- | --- |
| The building’s address | Base URL |
| The entry pass an app shows at the door | API key |
| The personal badge of a visitor | Access token, given when a user logs in |
| The list of rooms each badge opens | Roles & rules |
| The visitor book | Logs & usage |

### Two Developer sections

| Section | What you set there | How to open it |
| --- | --- | --- |
| Workspace | App login on or off, Login settings, Roles & rules, App users, Test as user | Select Workspace settings at the top of a base’s Developer |
| Base | The API on or off, API keys, API reference, Logs & usage, Request log, Storage API | Open Developer in the base |

### Set up in this order

1. In the workspace’s Developer, on **Overview**, turn on app login. You do this once for the whole workspace.
2. In this base’s Developer, on **Overview**, turn on the API.
3. On **Roles & rules**, choose who may read and write each table.
4. On **Login settings**, choose how people sign up and sign in. Skip this if your app has no login.
5. On **Test as user**, check that each kind of user sees only what they should.
6. Give the person who builds your app the **Base URL**, a public key and this guide. They start with **Your first app**.

### Common questions

**Does turning on the API make my data public?**

No. Every table starts locked for app users until you set rules. A secret key is different: it can reach everything, so only create one when you need it.

**Can I turn the API off again?**

Yes, on Overview, when app login is on too. Your apps stop working with this base until you turn it on again. Your data, keys, rules and app users are kept.

**Can I send these guides to the person who builds my app?**

Yes. Select **Download .md** on Documentation or API reference. The file has this guide, the Developer guide and the API reference, with the address of this base but no API key.

**Who can open the Developer section?**

Owners and co-owners. Workspace maintainers see the status, the logs and the API docs, but can’t change anything. This guide is open to everyone.

**Why are some menu items locked?**

They need the API or app login, which lets people sign in to your apps. Turn app login on in the workspace’s Developer, then the API on the base’s Overview. If app login can’t be turned on, ask the administrator of your SereniBase server.

<a id="guide-first-app"></a>

## Your first app

From an empty folder to a page where people log in and see a list of records. It takes one HTML file and no server of your own.

| Who | Does what |
| --- | --- |
| Owner | Turns on app login and the API, makes a public key, sets one rule and adds a test user |
| Frontend | One HTML page, and the helper file serenibase.js |
| SereniBase | Checks the key, the login and the rules, and sends the records |

### When it fails

| What you see | What to do |
| --- | --- |
| unauthorized (401) | The key is wrong or from another base |
| forbidden (403) | The rule is missing. Select the request on Logs & usage to see which one |
| An empty list | The table has no records, or the rule is Own and the records belong to nobody |
| not_found (404) | The table has another name. Upper and lower case count |
| Failed to fetch | The Base URL is wrong, or the server is not running |

### In SereniBase

1. In the workspace’s Developer, on **Overview**, turn on app login.
2. In the base’s Developer, on **Overview**, turn on the API and copy the **Base URL**.
3. On **API keys**, make a **public key** and copy it.
4. On **Roles & rules**, give **Authenticated** the choice **All** for reading the table Orders, or any table you have.
5. On **App users**, add a user with **Set a password**. Use your own email address.

### On your computer

1. Make a folder with the two files below: **serenibase.js** from **Connect a frontend**, and **index.html**.
2. If you read this in a base’s Documentation, the address and the key are filled in already. If not, put yours in serenibase.js.
3. Open a terminal in the folder and run **npx serve**. Opening the file by double-clicking doesn’t work: browsers don’t load modules that way.
4. Open the address it shows, log in with the test user, and see the records.

### Test it

1. Log in with a wrong password. The page must say so.
2. Log out. The list must be gone.
3. Open **Logs & usage** in the base. You see each request your page made.

### index.html

Next to **serenibase.js**, whose code is in **Connect a frontend**. The table is called **Orders** and has a field **Name**: change both to yours.

**index.html**

```html
<!doctype html>
<html lang="en">
  <meta charset="utf-8" />
  <title>My first app</title>

  <form id="login">
    <input name="email" type="email" placeholder="Email" required />
    <input name="password" type="password" placeholder="Password" required />
    <button>Log in</button>
  </form>
  <p id="message" role="alert"></p>
  <button id="logout" hidden>Log out</button>
  <ul id="orders"></ul>

  <script type="module">
    import { api, login, logout, isLoggedIn } from './serenibase.js'
    const $ = (id) => document.getElementById(id)

    async function show() {
      $('login').hidden = isLoggedIn()
      $('logout').hidden = !isLoggedIn()
      $('message').textContent = ''
      $('orders').replaceChildren()
      if (!isLoggedIn()) return
      const { data } = await api('/tables/Orders/records?limit=20')
      for (const order of data) {
        const item = document.createElement('li')
        item.textContent = order.fields.Name // textContent, never innerHTML: users can type HTML
        $('orders').append(item)
      }
      if (data.length === 0) $('message').textContent = 'No orders yet.'
    }
    const attempt = (work) => work().then(show).catch((e) => { $('message').textContent = e.message })

    $('login').addEventListener('submit', (event) => {
      event.preventDefault()
      const form = new FormData(event.target)
      attempt(() => login(form.get('email'), form.get('password')))
    })
    $('logout').addEventListener('click', () => attempt(logout))
    attempt(async () => {})
  </script>
</html>
```

<a id="guide-email-links"></a>

## Email links

How people confirm their email, reset their password and accept an invite. The **redirect address** is a page in your own frontend. SereniBase emails a link to it, and the page shows the right message or form. You don’t need a backend: the page uses only the public key.

| Who | Does what |
| --- | --- |
| Owner | Saves the redirect address in the workspace’s Login settings, under Redirects & origins. Sends invites from App users |
| Frontend | Has the sign-up and “Forgot password?” forms, and one callback page |
| SereniBase | Makes the token, sends the email, checks the token, and saves the password or confirms the email |

### What the page does for each type

| Type | The page shows | It calls |
| --- | --- | --- |
| verification | “Email confirmed” | /auth/verify-email with the token |
| password-reset | A form for a new password | /auth/password with the token and the new password |
| invite | “Welcome, choose a password” | /auth/password with the token and the new password |

### When it fails

| What you see | What to do |
| --- | --- |
| no_redirect_address | No address is saved for this base. The owner adds one |
| redirect_not_allowed | The redirect_url you sent isn’t saved. Compare them letter by letter, also the / at the end |
| invalid_one_time_token | The link was used already or has expired. Offer a new email; for an invite, the owner sends it again |
| password_policy_violation | The password is too weak. Show the message: it names the rule |
| account_setup_incomplete | The user logs in before they confirmed their email or chose a password. Offer to send the email again |
| No email arrives | Look in the spam folder, then at the user on App users: it shows if the email failed |

### The steps

1. Make one page in your app, for example **myapp.com/callback**.
2. Save its address in **Login settings › Redirects & origins**, without a token or type. Save the address you use while developing too, such as **http://localhost:3000/callback**.
3. In your sign-up and “Forgot password?” requests, send the address as **redirect_url**. It must be exactly one of the saved addresses. Without it, the first address is used.
4. The user signs up, asks for a password reset, or you invite them. SereniBase sends the email.
5. The user selects the link. Your page opens with a **token** and a **type** in its address.
6. The page looks at the type, shows the right message or form, and sends the token back. See the table below.
7. The page sends the user to your login page. They aren’t logged in automatically.

### Test it

1. Sign up with your own email address and open the link. Then log in.
2. Open the same link again. Your page must say that it was used already, and offer a new one.
3. Use “Forgot password?” and log in with the new password.
4. Invite a second address of yours from **App users**.

### The callback page in React

For plain JavaScript, see **The page that links in emails open** in Login settings, which also has the “Forgot password?” request.

**React**

```js
import { useEffect, useRef, useState } from 'react'
import { api } from './serenibase.js'

const messages = {
  invalid_one_time_token: 'This link was used already or has expired. Ask for a new one.',
}
const textOf = (e) => messages[e.code] ?? e.message

// The page at your redirect address, for example /callback
export function Callback() {
  const [{ token, type }] = useState(() => Object.fromEntries(new URLSearchParams(location.search)))
  const [message, setMessage] = useState('')
  const [done, setDone] = useState(false)
  const asked = useRef(false)

  useEffect(() => {
    if (type !== 'verification' || asked.current) return
    asked.current = true // in development React runs this twice, and a token works once
    api('/auth/verify-email', { method: 'POST', body: { token } })
      .then(() => { setMessage('Email confirmed. You can log in now.'); setDone(true) })
      .catch((e) => setMessage(textOf(e)))
  }, [token, type])

  async function savePassword(event) {
    event.preventDefault()
    const new_password = new FormData(event.target).get('password')
    try {
      await api('/auth/password', { method: 'POST', body: { token, new_password } })
      setMessage('Password saved. You can log in now.')
      setDone(true)
    } catch (e) {
      setMessage(textOf(e))
    }
  }

  const choosesPassword = type === 'invite' || type === 'password-reset'
  return (
    <main>
      {choosesPassword && !done && (
        <form onSubmit={savePassword}>
          <h1>{type === 'invite' ? 'Welcome! Choose a password' : 'Choose a new password'}</h1>
          <input name="password" type="password" autoComplete="new-password" required />
          <button>Save</button>
        </form>
      )}
      <p role="status">{message}</p>
      {done && <a href="/login">Log in</a>}
    </main>
  )
}
```

### Good to know

- Two requests **send** an email: /auth/forgot-password and /auth/resend-verification. Two **use** the token from it: /auth/password and /auth/verify-email.
- A token works once. Reset links work for 1 hour, confirmation and invite links for 7 days, unless the owner changed that.
- The answer to “Forgot password?” is the same whether or not the account exists. So show “If this email has an account, we sent a link”.
- In React’s development mode an effect can run twice. Call /auth/verify-email only once, or the second call says that the link was used already.
- Emails you send from App users open the first address, marked **Used in emails**. Put the address of your live app first before launch.

<a id="guide-which-key"></a>

## Which key do I use?

If users can see the code, use the **public key**. If only your own server runs it, you may use a **secret key**. When you are not sure, use the public key.

### When you need it

- **Why the public key is safe:** it only says which app is calling. What the caller may do comes from Roles & rules, and every table is locked until you set them.
- **Why the secret key is not:** it skips every rule. Whoever has it can read, change and delete all records of the base.

| Where your code runs | Key |
| --- | --- |
| A website, React, Vue or Angular | Public |
| A mobile or desktop app | Public |
| A browser extension | Public |
| Your own server, or a scheduled job on it | Secret |
| Server code of Next.js, Nuxt and the like | Secret, or public with the user’s token when the rules should apply |
| A tool such as Postman, on your own computer | Either |

### Test it

1. Open your live website, then the browser’s developer tools (F12), and search all files for **sk_live_**. There must be no result.
2. With only the public key, ask for a private table, as in the code of **Test as user**. The answer must be 403.

### If a secret key was in your website

1. **Revoke** it on API keys right away. Removing it from the code is not enough: others may have copied it.
2. Look on **Logs & usage** for requests you don’t know.
3. Make a new one and keep it on your server.

### Good to know

- The SereniBase SDK refuses a secret key in a browser. Plain requests can’t check that for you.
- A setting whose name starts with VITE_, NEXT_PUBLIC_ or REACT_APP_ ends up in your website. Never put a secret key in one.

<a id="guide-need-backend"></a>

## Do I need my own backend?

Often not. A frontend with SereniBase is enough when every person only does things they may do themselves. You need a small server of your own when something must not be decided in the browser, because users can change what their browser sends.

| You want to | Your own backend? |
| --- | --- |
| Show a catalogue, a blog or a price list | No |
| Let people sign up, log in and reset their password | No |
| Let people save and see their own notes, orders or bookings | No, use rules with Own |
| Upload photos and documents | No |
| Take a payment | Yes. The payment provider’s secret key and its confirmation belong on a server |
| Calculate a price or a discount that nobody may change | Yes |
| Set a field users may not change, such as paid or role | Yes |
| Send your own emails or text messages | Yes |
| Use another service that needs a secret key | Yes |
| Run something every night | Yes, a scheduled job is enough |

### How a small backend fits in

1. Your app keeps talking to SereniBase directly for everything that needs no backend.
2. For a payment, your app calls your server and sends the user’s access token along.
3. Your server asks SereniBase whose token it is, looks up the price itself and does the work.
4. It saves the result with the secret key, with the user as **owner**, so they see it in the app. See **Connect a backend**.

### Test it

1. Log in as a normal user and try to change the protected field with the public key. It must be refused.
2. Send your own server a wrong price. It must ignore it and use its own.

### Save something for a user from your server

Uses **serenibase-server.js** from Connect a backend.

**Backend (Node.js)**

```js
import { server } from './serenibase-server.js'

// user is what /auth/userinfo answered for the access token your app sent along: see Connect a backend, step 3.
// The amount comes from your own payment provider, never from the browser
export const savePayment = (user, orderId, amount) =>
  server('/tables/Payments/records', {
    method: 'POST',
    headers: { 'Idempotency-Key': `payment-${orderId}` }, // a second try doesn't save it twice
    body: { owner: user.sub, fields: { Order: [orderId], Amount: amount } },
  })
```

### Good to know

- A rule covers the whole record. Who may write an order may also write its **price** and **paid** fields. Keep such fields in a separate table that users can only read, and let your server fill it.
- Hiding a field on the page doesn’t protect it.

<a id="guide-stay-signed-in"></a>

## Login and staying signed in

After login your app gets two tokens. The **access token** goes along with every request and works for 15 minutes. The **refresh token** gets a new pair when it has expired. Users don’t notice any of this, and log in again only after 30 days.

| Who | Does what |
| --- | --- |
| Owner | Decides on Login settings how long both work and how many devices one user may have |
| Frontend | Keeps the tokens, renews them and logs out. The helper file serenibase.js does this for you |
| SereniBase | Checks the password, makes the tokens and ends the login when you block someone |

### When it fails

| What you see | What to do |
| --- | --- |
| invalid_credentials | Wrong email or password. After several wrong passwords the right one is refused for a while too. Offer “Forgot password?” |
| account_setup_incomplete | The email isn’t confirmed yet. Offer to send it again |
| app_access_required | The user has an account but may not use this app. The owner gives access on App users |
| user_disabled | The user is blocked. Only the owner can change that |
| invalid_token | The access token has expired. Renew it, once |
| session_revoked or token_revoked | The login has ended. Show the login page |
| Users are logged out at random | A refresh token works once. Two renewals at the same time end the login, so renew only once, as the helper does |

### The steps

1. **Log in:** send the email and password to /auth/login. You get both tokens.
2. **Use:** send the access token as **Authorization: Bearer** with every request, next to the public key.
3. **Renew:** when an answer is 401 with the code **invalid_token**, send the refresh token to /auth/refresh, save both new tokens, and repeat the request once.
4. **Log out:** send the refresh token to /auth/logout and forget both tokens.

### Test it

1. Set **Access token lifetime** to 1 minute on a test workspace. Your app must keep working after that minute.
2. Reload the page. The user must still be logged in.
3. Block the test user on App users. At the next renewal your app must show the login page.

### What the helper does for you

With **serenibase.js** you only write this. The login, the renewal and the retry are in the helper.

**Frontend (JavaScript)**

```js
import { api, login, logout, isLoggedIn } from './serenibase.js'

const messages = {
  invalid_credentials: 'Wrong email or password.',
  account_setup_incomplete: 'Confirm your email first. We can send the link again.',
  app_access_required: 'Your account can’t use this app yet.',
  user_disabled: 'Your account is blocked.',
}

export async function onLogin(email, password) {
  try {
    await login(email, password)
    return null
  } catch (e) {
    return messages[e.code] ?? e.message
  }
}

// On every page that needs a login. The login can end at any time, so look again after each error
export async function loadOrders() {
  try {
    return (await api('/tables/Orders/records')).data
  } catch (e) {
    if (!isLoggedIn()) location.href = '/login'
    throw e
  }
}

export const onLogout = () => logout().finally(() => { location.href = '/login' })
```

### Good to know

- Keep the access token in memory. In **localStorage** a harmful script can find it, even days later.
- The helper keeps the refresh token in **sessionStorage**, so the login ends when the tab is closed and a new tab asks for it again.
- Users have one account for every app of the workspace, but log in to each app.

<a id="guide-role-examples"></a>

## Roles and rules: four examples

Find the example that looks like your app, and copy its rules. What each choice means is explained in **Roles & rules**.

### 1. Public catalogue: everyone may look, only staff may change

| Role | Products: read | Products: write |
| --- | --- | --- |
| Anonymous | All | None |
| Authenticated | All | None |
| staff | All | All |

### 2. Private notes: each user sees only their own

| Role | Notes: read | Notes: write |
| --- | --- | --- |
| Anonymous | None | None |
| Authenticated | Own | Own |

### 3. Shop: customers see their own orders, and can’t change what they paid

| Role | Products | Orders | Payments |
| --- | --- | --- | --- |
| Anonymous | Read All | None | None |
| Authenticated | Read All | Read Own, write Own | Read Own |
| manager | Read All, write All | Read All, write All | Read All |
| Your own server, with a secret key | Everything | Everything | Everything. It adds each payment, with the customer as owner |

### 4. Team app: everyone in the team works on the same tasks

| Role | Tasks: read | Tasks: write | Salaries |
| --- | --- | --- | --- |
| Anonymous | None | None | None |
| Authenticated | None | None | None |
| member | All | All | None |
| lead | All | All | Read All, write All |

### Set up an example

1. On **Roles & rules**, make the roles, for example “manager”.
2. Choose the base and set the rules as in the table. Set **every** table, also those that stay None.
3. On **App users**, give each person their role.
4. For the team app, turn off **Let people sign up**, so only people you invite get in.

### Test it

1. Use **Test as user** for each role and each table, also for Anonymous.
2. For Own: log in to your app as two different users. Each must see only their own records.

### Good to know

- A user with two roles may do everything that either of them allows.
- Records made in SereniBase itself or by your server belong to nobody. Choose an owner in the record’s menu with **Set owner**, or let your server send **owner**.
- In the shop, an order’s total must not be trusted when the customer writes it. That is why payments are in their own table.

<a id="guide-lists"></a>

## Lists, search and paging

Show long lists piece by piece, let people search and filter, show data of linked tables, and keep a list up to date.

| You want | Add to the address |
| --- | --- |
| Only open orders | filter[Status]=Open |
| Price from 100 to 500 | filter[Price][gte]=100 and filter[Price][lte]=500 |
| One of several values | filter[Status][in]=Open,Paused |
| Newest first | sort=-created_at |
| A search box | search=acme |
| 20 at a time | limit=20 |
| The customer’s name with each order | expand=Customer |
| Orders of customers in India | filter[Customer.Country]=India |
| The number of results | count=true, on the first page only |
| Only some fields | select=Name,Price |

### When it fails

| What you see | What to do |
| --- | --- |
| bad_request about a cursor | The filter, search or sort changed. Start again from the first page |
| bad_request: No field named … | Check the name. Upper and lower case count |
| forbidden with expand | The user may not read the linked table, or only their own records of it |
| query_timeout | Ask for fewer records or a narrower filter |
| rate_limited | You ask too often. Search only when the user stops typing for a moment |

### Load more, or Next and Previous

1. Ask for the first page. The answer has **has_more** and **next_cursor**.
2. For the next page, send the same request with **cursor** set to next_cursor. Don’t change the filter or the sort in between.
3. Stop when has_more is false. Hide the button then.
4. For **Previous**, remember the cursors of the pages the user has seen, as in the code.

### Notice changes of others

1. SereniBase doesn’t call your app when a record changes. Ask again from time to time: every 30 seconds is enough for most lists.
2. Ask only for what changed since the last time, with **filter[updated_at][gte]**, and use the newest updated_at you got for the next question.
3. Stop while the page isn’t visible, and ask right away when the user comes back.
4. Deleted records don’t show up this way. Load the whole list again now and then, or use a field such as Archived instead of deleting.

### Test it

1. Set the limit to 2 and select “Load more” until the end. Every record must come once.
2. Search for something that doesn’t exist. Your page must say that there are no results.

### Load more, and Next and Previous

**Load more (React)**

```js
import { useEffect, useState } from 'react'
import { api } from './serenibase.js'

const pageOf = (cursor) => {
  const query = new URLSearchParams({ 'filter[Status]': 'Open', sort: '-created_at', limit: '20', ...(cursor && { cursor }) })
  return api(`/tables/Orders/records?${query}`)
}

export function OpenOrders() {
  const [orders, setOrders] = useState([])
  const [cursor, setCursor] = useState(null) // of the next page; null when there is none
  const [busy, setBusy] = useState(true)

  const add = ({ data, meta }) => {
    setOrders((shown) => [...shown, ...data])
    setCursor(meta.has_more ? meta.next_cursor : null)
    setBusy(false)
  }
  useEffect(() => {
    let current = true
    pageOf().then((page) => current && add(page))
    return () => { current = false }
  }, [])

  return (
    <>
      <ul>{orders.map((order) => <li key={order.id}>{order.fields.Name}</li>)}</ul>
      {cursor && <button disabled={busy} onClick={() => { setBusy(true); pageOf(cursor).then(add) }}>Load more</button>}
    </>
  )
}
```

**Next and Previous (JavaScript)**

```js
import { api } from './serenibase.js'

// The cursor of each page seen so far. The first page has none
const cursors = [null]
let page = 0

export async function showPage(number) {
  const cursor = cursors[number]
  const query = new URLSearchParams({ sort: 'Name', limit: '20', ...(cursor && { cursor }) })
  const { data, meta } = await api(`/tables/Customers/records?${query}`)
  page = number
  if (meta.has_more) cursors[page + 1] = meta.next_cursor
  return { records: data, hasPrevious: page > 0, hasNext: meta.has_more }
}

export const nextPage = () => showPage(page + 1)
export const previousPage = () => showPage(page - 1)
```

### Check for changes

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

// Calls onChange with the records that were added or changed. Returns a function that stops it
export function watch(table, onChange, seconds = 30) {
  let since = null // the newest updated_at seen, by the server's clock
  let last = new Set() // what was already seen with exactly this time
  let busy = false

  async function check() {
    if (busy || document.hidden) return
    busy = true
    try {
      if (since === null) {
        // The first time: only find out where to start
        const { data } = await api(`/tables/${encodeURIComponent(table)}/records?sort=-updated_at&limit=1`)
        since = data[0]?.updated_at ?? '1970-01-01T00:00:00Z'
        last = new Set(data.map((r) => r.id + r.updated_at))
        return
      }
      let cursor = null
      do {
        const query = new URLSearchParams({ 'filter[updated_at][gte]': since, sort: 'updated_at', limit: '200', ...(cursor && { cursor }) })
        const { data, meta } = await api(`/tables/${encodeURIComponent(table)}/records?${query}`)
        const changed = data.filter((r) => !last.has(r.id + r.updated_at))
        if (changed.length > 0) onChange(changed)
        if (data.length > 0) {
          const newest = data.at(-1).updated_at
          last = new Set(data.filter((r) => r.updated_at === newest).map((r) => r.id + r.updated_at))
          if (!meta.has_more) since = newest
        }
        cursor = meta.has_more ? meta.next_cursor : null
      } while (cursor)
    } catch (e) {
      console.warn('Could not check for changes; trying again later.', e.message)
    } finally {
      busy = false
    }
  }

  check()
  const timer = setInterval(check, seconds * 1000)
  document.addEventListener('visibilitychange', check)
  return () => {
    clearInterval(timer)
    document.removeEventListener('visibilitychange', check)
  }
}
```

### Save without overwriting someone else

When two people change the same field, the last one wins. These two ways prevent that.

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

// An edit form: save only if nobody changed the record since you read it.
// Send updated_at as the text you got. A JavaScript Date drops the last digits, and then it never matches
export async function save(order, fields) {
  try {
    return (await api(`/tables/Orders/records/${order.id}`, { method: 'PATCH', body: { fields, if_updated_at: order.updated_at } })).data
  } catch (e) {
    if (e.code === 'record_changed') throw new Error('Someone else changed this order. Reload it and try again.')
    throw e
  }
}

// A number: say how much to add, not what it becomes
export const sellOne = (productId) =>
  api(`/tables/Products/records/${productId}`, { method: 'PATCH', body: { fields: { Stock: { add: -1 } } } })
```

### Good to know

- There are no page numbers such as “Page 3 of 12”: they are slow on large tables, and wrong as soon as someone adds a record.
- Filters are joined with “and”. For “or”, see **where** in API reference.
- Formula fields aren’t in the answers yet. Calculate them in your app.

<a id="guide-go-live"></a>

## Go live

What to check before real people use your app. Do it in this order; it takes about an hour.

| Who | Does what |
| --- | --- |
| Owner | Rules, login settings, keys and the test with real emails |
| Frontend | The live address, and no test values left in the app |
| Administrator of the server | HTTPS, the server’s address, email and backups |

### Keep testing and real data apart

1. Make a separate **base** for testing, with the same tables. It has its own address, keys and records.
2. Let your app read the Base URL and key from its settings, so the test version and the live version use different ones.
3. App users belong to the workspace. If test users shouldn’t be in the live app, use a separate **workspace** too.

### On the server, with its administrator

1. The server has its own address with **https://**. Browsers block requests from an https website to an http address.
2. The server knows its public address, so links to files work outside your network (**FILE_PUBLIC_URL**).
3. Email works: **Services that need attention** on Overview is not there.
4. If a proxy such as nginx is in front of the server, its address is in **TRUSTED_PROXIES**, or all visitors share one limit. It must also let through uploads of up to 40 MB.
5. Backups are made, and somebody has tried to restore one.

### In the Developer section

1. Test **Anonymous** with Read and Write on every table with personal data. Each answer must be **Denied**.
2. On **Login settings › Redirects & origins**, put the live address of your callback page first, with https.
3. Add your live website to **Allowed origins**. Every other website is then refused, also localhost.
4. Revoke the keys you made for testing, and turn off **Base management API** and **User management API** if no server uses them.
5. On **Documentation**, check that **Private docs** is on.

### The last test, on the live address

1. Sign up with a real email address, confirm it, log in and out, and reset the password. Do it on a phone too.
2. Look for **sk_live_** in your website’s files, as in **Which key do I use?**
3. Look at **Logs & usage** on the first days. Many 403 or 429 answers mean that a rule or a limit doesn’t fit.

### Good to know

- A visitor may make 60 requests a minute and a logged-in user 120. People in one office can share the visitors’ limit, so load a page with few requests. The administrator can change the limits.
- Going back to the test version of your app doesn’t bring back deleted records. Only a backup does.

<a id="guide-files"></a>

## Files

Let people upload a file, show it on a page and attach it to a record, such as a photo of a product.

| Who | Does what |
| --- | --- |
| Owner | Turns on the Storage API, makes a folder and sets who may upload and download |
| Frontend | Sends the file, and asks for a link to show it |
| SereniBase | Checks the size, the type and for viruses, and keeps the file |

### When it fails

| What you see | What to do |
| --- | --- |
| feature_disabled | The Storage API is off, or uploading or deleting is |
| forbidden | The folder rules don’t allow it |
| payload_too_large | The file is over the largest size on Storage API |
| validation_failed | The type isn’t allowed, or a virus was found |
| The image stops showing after an hour | The link has expired. Save the path, not the link, and ask for a new one |
| The other files of the record are gone | The attachment field is the whole list. Send the files it has together with the new one |

### The steps

1. On **Storage API**, turn it on and add a folder, for example **photos**.
2. Select **Folder rules** and give Authenticated **Own** for both download and upload.
3. Your page lets the user choose a file and sends it to **/storage/photos/** followed by a name of your choice.
4. To show it on the page, ask for a link. An image tag can’t send your key, so it can’t open the file without one.
5. To attach it to a record, save it in an **attachment** field. The record then keeps its own copy.

### Test it

1. Upload a photo and a file of a type you don’t allow. The second must be refused.
2. Log in as another user and ask for the first user’s file. With Own it must be refused.

### Upload a photo and attach it to a record

The table is **Products**, and **Photos** is an attachment field. More requests are in **Storage API**.

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

// file comes from <input type="file">
export async function addPhoto(product, file) {
  // A unique name, so nobody's file is replaced
  const path = `photos/${crypto.randomUUID()}-${encodeURIComponent(file.name)}`
  const { data: uploaded } = await api(`/storage/${path}`, { method: 'PUT', body: file })

  // The field is the whole list: send the photos it has, and the new one
  const Photos = [...(product.fields.Photos ?? []), uploaded]
  const { data } = await api(`/tables/Products/records/${product.id}`, { method: 'PATCH', body: { fields: { Photos } } })
  return data
}

// Each photo of a record has a url for an <img>. It works for 1 to 2 hours: read the record again for a new one
export function showPhotos(product, list) {
  list.replaceChildren(...(product.fields.Photos ?? []).map((photo) => {
    const img = document.createElement('img')
    img.src = photo.url
    img.alt = photo.title
    return img
  }))
}
```

### Good to know

- Two users can choose the same file name. Put something unique in the path, as in the code, or the second upload is refused or replaces the first.
- Make a folder **public** only for files everyone may see, such as logos.

<a id="guide-overview"></a>

## Overview

The main switches: app login for the workspace, and the API of each base. It also shows the address of the API and what is left to set up.

### Workspace › Overview

| Setting | Default | What it does |
| --- | --- | --- |
| App login | Off | Lets people sign in to your apps. Needed before a base can turn on its API. Turning it off stops every API of the workspace, also for secret keys |

### Base › Overview

| Setting | Default | What it does |
| --- | --- | --- |
| API | Off | Opens this base to your apps. Turning it off stops them; keys, rules and users are kept |
| Base URL | Made for you | The address your apps use. It never changes, also when you rename the base or turn the API off and on |
| Base management API | Off | Lets your server create, change and delete tables and fields. Also needs a secret key that can change tables and fields |
| User management API | Off | Lets your server add, list and block app users and set their roles. Also needs a secret key that can manage app users, or a role that can |

### Follow the setup checklist

1. **API on**: the base answers requests.
2. **Keys made**: there is at least one public and one secret key. You only need a secret key if you have a server.
3. **Access rules set**: at least one role may use a table. Until then app users see nothing.
4. **Rules in step with the login service**: if it says Pending, select **Sync now**.
5. **Login settings saved**: you looked at them and saved them once.

### Good to know

- Changing tables through the Base management API is for real: deleting a table or field also deletes its data.
- The documentation pages of the API (Swagger UI, ReDoc and the OpenAPI spec) show the names of your tables and fields, but no records. For a new base they are private. Bases from before this setting stay open to everyone with the address until you turn on **Private docs** on Documentation.
- **Services that need attention** names a service of your server that is missing or doesn’t answer, and what doesn’t work without it. Show it to the administrator of your server.

<a id="guide-keys"></a>

## API keys

An API key is an entry pass for an app or a server. Every request to this base must show one. There are two kinds: public and secret.

|  | Public key (pk_) | Secret key (sk_) |
| --- | --- | --- |
| Use it in | A website or mobile app | Your own server only |
| What it can do | Only what Roles & rules allow | Read and change every record; the rules don’t apply |
| Can others see it? | Yes, that is fine | No, never. Treat it like a master password |
| Can you see it again? | Copy it when you create it. Overview also shows one public key under Connect your app | No, it is shown once, when you create it |
| Does a user have to log in? | Only for data that Anonymous may not see | No |

### Settings of a new key

| Setting | Default | What it does |
| --- | --- | --- |
| Name | Empty | Where the key is used, up to 80 characters. Only you see it |
| Kind | The kind you select Add under | Public for apps, secret for servers. It can’t be changed later |
| Expires | Never | Never, 30 days, 90 days or 1 year. An expired key stops working and can’t be extended: make a new one in time |
| Can change tables and fields | Off | Secret keys only. Works while the Base management API is on |
| Can manage app users | Off | Secret keys only. Works while the User management API is on |

### Create a key

1. Open **API keys** and select **New key**.
2. Give it a name that says where it is used, such as “Web app” or “Billing server”.
3. Choose **Public key** or **Secret key**. If you are not sure, choose public.
4. Choose when it expires, then select **Create key**.
5. Copy the key now: the list shows only its first characters. Store a secret key somewhere safe, such as a password manager.

### If a secret key leaks

1. Select **Revoke** next to the key right away. It stops working and can’t be turned back on.
2. Create a new secret key and put it on your server. Your server can’t reach this base until it has the new key.

### Example

A shop has a website and a nightly stock update. The website uses a public key, so visitors only see what the rules allow. The stock update runs on the shop’s own server with a secret key, because it must change every product and nobody is there to log in.

### Use a key

Every request carries the key in the **X-Api-Key** header. A frontend uses the public key. A backend reads its secret key from its own settings, never from the code.

**Frontend (JavaScript)**

```js
const answer = await fetch('https://your-serenibase-server/api/v1/bs_…/tables', {
  headers: { 'X-Api-Key': 'pk_live_…' },
})
const { data, error } = await answer.json()
console.log(error ? error.message : data)
```

**Backend (Node.js)**

```js
// Start your server with SERENIBASE_SECRET_KEY=sk_live_… in its settings
const answer = await fetch('https://your-serenibase-server/api/v1/bs_…/tables', {
  headers: { 'X-Api-Key': process.env.SERENIBASE_SECRET_KEY },
})
const { data, error } = await answer.json()
console.log(error ? error.message : data)
```

**cURL**

```bash
curl "https://your-serenibase-server/api/v1/bs_…/tables" -H "X-Api-Key: pk_live_…"
```

### Change tables and fields from your server

Needs **Base management API** on Overview, and a secret key with **Can change tables and fields**.

**cURL**

```bash
# Add a text field "Status" to the table Orders
curl -X POST "https://your-serenibase-server/api/v1/bs_…/tables/Orders/columns" \
  -H "X-Api-Key: $SERENIBASE_SECRET_KEY" -H "Content-Type: application/json" \
  -d '{"title": "Status", "uidt": "text", "meta": {"default": "draft"}}'
```

### Good to know

- Never put a secret key in a website, a mobile app, an email or a chat message.
- Use a separate key for each app or server. You can then revoke one without stopping the others.
- Only select **Can change tables and fields** for a secret key that really needs it.
- Only select **Can manage app users** if your server must add or list users, change their roles or block them. It works while **User management API** is on in Overview. Blocking a user blocks them on every base of the workspace.

### Common questions

**How do I replace a key without stopping my app?**

Create the new key first, put it in your app or server, and check that **Last used** changes for the new key. Then revoke the old one.

**Does every request need an API key?**

Yes, also when the user is logged in.

**What is the difference between an API key and an access token?**

The key says which app is calling. The access token says which person is logged in to that app. An app with a login sends both.

**Can I use a public key without a login?**

Yes. The request then counts as **Anonymous** and gets only what the Anonymous role may do.

**Are there test keys?**

No. Make a separate base for testing, with its own keys and records, so a mistake never touches real data. See **Go live**.

**I lost my secret key. What now?**

It can’t be shown again. Create a new one, use it on your server, then revoke the old one.

**Is this the same as the secret keys in the server’s settings file (.env)?**

No. Those belong to the SereniBase installation and are managed by its administrator. An API key belongs to one base and is made here.

<a id="guide-login"></a>

## Login settings

Decide how people sign up and sign in to your apps, which emails they get and what you ask them when they register.

| Tab | What you set there |
| --- | --- |
| Sign-in & security | Who may sign up, password rules, and how long people stay signed in |
| Emails | The sender name, how long links in emails work, and the text of the emails users get |
| User profile | What you ask for, such as a name, phone number or company |
| Redirects & origins | Where links in emails take people, for each base, and which websites your apps run on |

### Sign-in & security

| Setting | Default | What it does |
| --- | --- | --- |
| App access: Every app | Default | Every user of the workspace can sign in to every app |
| App access: Only apps where the user has a role | — | Users need a role in the app, or to be given access to it. Works with up to 19 roles |
| App access: Only apps the user was given | — | You choose the apps of each user on App users. Someone who signs up gets the app they signed up in |
| New users get | No roles | Roles given to everyone who signs up or is added. Users who already have an account keep their roles |
| Anonymous rules also apply to signed-in users | On | Signed-in users can do everything visitors can, plus what their roles give |
| Let people sign up | On | Off: only people you add or invite can sign in |
| Verify email before sign-in | On | New users must open the link in an email first |
| Minimum length | 10 | Characters in a password, 8 to 128 |
| Require a letter and a digit | On | A password needs at least one of each |
| Lock after failed sign-ins | 5 | Wrong passwords before the account is locked for a while. 0 turns it off, 100 is the most |
| Stay signed in for | 30 days | After this, users sign in again. 1 to 365 days |
| Devices per user | 5 | One more device signs out the oldest. 0 means no limit, 100 is the most |
| Access token lifetime | 15 minutes | How long a login pass works before the app renews it. 1 to 1440 minutes |

### Emails

| Setting | Default | What it does |
| --- | --- | --- |
| Sender name | Set by the server | The name people see as the sender, up to 100 characters |
| Mark invited users as verified | On | Opening the invite proves that the address is theirs |
| Mark added users as verified | On | For users you add with a password |
| Invite link | 7 days | How long it works, 1 to 30 days |
| Verify email link | 7 days | How long it works, 1 to 30 days |
| Reset password link | 1 hour | How long it works, 1 to 72 hours |
| Texts of the emails | Built-in | Verify email, Reset password, Welcome and Invite. Use built-in goes back to our text |

### User profile: settings of a custom attribute

| Setting | Default | What it does |
| --- | --- | --- |
| Name | Empty | Used by the app, such as company. A new name counts as a new attribute, so the old values are lost |
| Required | Off | People can’t leave it empty |
| On the sign-up form | On | Off: people don’t fill it in, you do, on App users |
| Max length | No limit | The most characters in a value |
| Values per user | 1 | More than 1 for a list, such as tags |
| Options | Free text | A list to choose from, one per line, up to 100 |
| Pattern | None | A regular expression that the value must match, for example for phone numbers |

### Redirects & origins

| Setting | Default | What it does |
| --- | --- | --- |
| Redirect addresses | None | The pages of your app that links in emails open. Up to 20 for each base. Emails you send use the first one, marked Used in emails; your app can ask for another. http:// only for localhost |
| Allowed origins | Any website | The websites whose pages may use a public key, up to 20. Once there is one, every other website is refused |

### Before your app goes live

1. On **Sign-in & security**, decide if anyone may sign up. If you turn **Let people sign up** off, only people you add or invite can sign in.
2. Turn **Verify email before sign-in** on if you want to be sure email addresses are real.
3. On **Redirects & origins**, choose the base and add a redirect address. This is the page of your app that links in emails open. Ask your app builder for it.
4. Select **Save changes**.

### Limit who may use which app

1. On **Sign-in & security**, find **App access** and choose who may use each app.
2. Read how many people would lose access. If that is not what you want, choose **Give current users access, then change**.
3. New users then need a role or access, depending on your choice. Give it on **App users**.

### Write your own emails

1. On **Emails**, select **Edit** next to the email.
2. Write the subject and the text. The text is HTML; ask your app builder if you want more than plain sentences.
3. Put {{link}} where the button or link goes. You can also use {{first_name}}, {{workspace}} and {{expires_in}}.
4. Check the preview, select **Apply**, then **Save changes**.

### Example

A company builds an app for its own staff. It turns **Let people sign up** off and invites each employee by email, so no outsider can register.

### Sign-up form

Uses **serenibase.js** from Connect a frontend. Custom attributes are lists, also when there is one value.

**Frontend (JavaScript)**

```js
import { api, login } from './serenibase.js'

// The fields to show, as set on User profile
const { data: profile } = await api('/auth/user-profile')
console.log(profile.fields, profile.attributes)

// The page the email's link opens. It must be a saved redirect address, letter for letter
const redirect_url = `${location.origin}/callback`

export async function signUp({ email, password, firstName, company }) {
  const { data: user } = await api('/auth/signup', {
    method: 'POST',
    body: { email, password, first_name: firstName, attributes: { company: [company] }, redirect_url },
  })
  if (user.pending_activation) return 'Check your email to confirm your address.'
  await login(email, password)
  return 'Welcome!'
}
```

### The page that links in emails open

Put this page at a redirect address of the base. Links arrive with a **token** and a **type** in the address. A token works once. The whole flow is in **Email links**.

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

const params = new URLSearchParams(location.search)
const token = params.get('token')
const type = params.get('type')
history.replaceState(null, '', location.pathname) // keep the token out of the browser history

// Sign-up: confirm the address right away
if (type === 'verification') {
  await api('/auth/verify-email', { method: 'POST', body: { token } })
}

// Invite and password reset: show a password form, then call this
export async function choosePassword(newPassword) {
  if (type !== 'invite' && type !== 'password-reset') return
  await api('/auth/password', { method: 'POST', body: { token, new_password: newPassword } })
}

// "Forgot password?" and "Send the email again" links. The answer never tells whether the account exists.
// redirect_url must be a saved redirect address; without it the link opens the first one
const redirect_url = `${location.origin}/callback`
export const forgotPassword = (email) => api('/auth/forgot-password', { method: 'POST', body: { email, redirect_url } })
export const sendAgain = (email) => api('/auth/resend-verification', { method: 'POST', body: { email, redirect_url } })
```

### Good to know

- These settings apply to **every base in the workspace**. Only redirect addresses are set for each base.
- Default roles, the Anonymous setting and allowed origins used to be set for each base. If the screen says that each base still uses its own value, save them once to use one value everywhere.
- Without a redirect address, you can’t invite users, and people can’t sign up while email verification is on.
- Removing a custom attribute from the user profile deletes its values for every user when you save.
- **Allowed origins** stop other websites from using your public key in a browser. They don’t stop a program that isn’t a browser, so the rules must still protect your data. Remember to add localhost while you develop.

### Common questions

**What is “Access token lifetime”?**

How long a login pass is valid before the app has to renew it. Apps can do this in the background, so users don’t notice. Leave it as it is unless your app builder asks for a change.

**What does “Lock after failed sign-ins” do?**

It locks an account for a while after too many wrong passwords, to stop people from guessing. 0 turns it off.

<a id="guide-rules"></a>

## Roles & rules

A role is a group of users, such as “customer” or “manager”. A rule says what that role may do with a table. Together they protect your data in every app that uses a public key. Roles are one list for the workspace; each base has its own rules for them.

| Built-in role | Who it is |
| --- | --- |
| Anonymous | Anyone who uses your app without logging in |
| Authenticated | Everyone who is logged in |

### What you can choose for a table

| Choice | Read | Write |
| --- | --- | --- |
| None | The role can’t see the records | The role can’t add, change or delete |
| Own | Only records that the user created | Add records, and change and delete only their own |
| All | Every record | Add records, and change and delete every record |

### What you can choose for a storage folder

| Choice | Download | Upload |
| --- | --- | --- |
| None | The role can’t see or download files | The role can’t upload or delete |
| Own | Only files that the user uploaded | Upload files, and replace and delete only their own |
| All | Every file | Upload files, and replace and delete every file |

### Settings of a role

| Setting | Default | What it does |
| --- | --- | --- |
| Name | Empty | Up to 40 characters. Renaming keeps its users and rules, but tell your app builder: code may use the name |
| Description | Empty | A note for yourself |
| New users get this role | Off | Everyone who signs up from now on gets it, in every app |
| Management: User management | Off | Its users can invite, list and block app users and change their roles from your app, up to what their own roles allow. Set for each base. Works while the User management API is on |
| Management: Base management | Off | Its users can create, change and delete tables and fields from your app. Deleting a table deletes its records. Set for each base. Works while the Base management API is on |
| Anonymous rules also apply to signed-in users | On | Shown at the Anonymous role. Signed-in users can do everything visitors can, plus what their roles give |

### Set who may use a table

1. Open **Roles & rules** in the workspace’s Developer, go to **Rules of each base** and choose the base.
2. Pick the role on the left and find the table’s row.
3. In the first box, choose what the role may **read**. In the second, what it may **write**: add, change and delete.
4. Choose **None** for no access, **Own** for only the records a user created, or **All** for every record.
5. Select **Save rules**, then check the result on **Test as user**.

### Make your own role

1. Select **New role** and name it, for example “manager”.
2. Set its rules and save. To set many tables at once, tick them first.
3. Give it to people on **App users**. To give it to everyone who signs up, turn on **New users get this role**.

### Example

In a shop, Anonymous may read Products, so visitors can browse. Only the “manager” role may write to Products. Anonymous has None on Orders. Customers have Own for both read and write on Orders, so each customer sees and changes only their own orders.

### Hide what the user can’t do

Ask once after login. This only makes your screens tidy: the server checks the rules on every request, whatever your app shows.

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

// Works for visitors too. read and write are 'all', 'own' or 'none'
const { data: me } = await api('/auth/permissions')

export const hasRole = (role) => me.roles.includes(role)
export const may = (action, table) => (me.tables.find((t) => t.name === table)?.[action] ?? 'none') !== 'none'

document.querySelector('#admin').hidden = !hasRole('manager')
document.querySelector('#new-order').hidden = !may('write', 'Orders')
```

### Work with rules in your code

You don’t send roles or rules. The server looks up the user of the access token and applies them to every request.

**Frontend (JavaScript)**

```js
import { api, isLoggedIn } from './serenibase.js'

// With Read "Own" on Orders, the same request gives each user their own orders only
export async function myOrders() {
  try {
    return (await api('/tables/Orders/records')).data
  } catch (e) {
    if (e.code === 'app_access_required') throw new Error('Your account can’t use this app.')
    if (e.code === 'forbidden') throw new Error(isLoggedIn() ? 'You can’t see orders.' : 'Log in to see your orders.')
    throw e
  }
}
```

**Backend (Node.js)**

```js
import { server } from './serenibase-server.js'

// Give your server's own users their rules: send the user's access token with a PUBLIC key.
// With a secret key the rules don't apply, whatever token you send
export const ordersOf = (accessToken) =>
  server('/tables/Orders/records', {
    headers: { 'X-Api-Key': 'pk_live_…', Authorization: `Bearer ${accessToken}` },
  })
```

### Good to know

- Set **Own** for both read and write. A record gets an owner only when it is added by a user whose write rule is Own. Someone with Own for read and All for write doesn’t see the records they add.
- Records added in SereniBase itself or with a secret key have no owner. Users with **Own** don’t see them.
- With **Own** on a table, apps can’t reach its records through a link from another table. They have to ask for that table itself.
- A new table is locked for every role until you set its rules.
- What Anonymous may read, anyone with your app can read. Never open tables with personal data to it.
- **All** for write includes deleting any record in the table.
- Saved rules apply to the next request. Nobody has to sign in again.
- Rules don’t limit secret keys.

### Common questions

**A user has two roles. Which one counts?**

Both. The user may do everything that at least one of their roles allows. Every signed-in user also has Authenticated.

**What does “Anonymous rules also apply to signed-in users” do?**

When it is on, people who log in keep everything visitors can do, and get what their roles allow on top. When it is off, only their roles count.

**A table says “Pending”. What do I do?**

Select **Sync now**. The table can’t be given rules until then.

**Can I set the rules for just one table?**

Yes. Open that table’s settings and choose **API access**. They are the same rules, so a change in one place shows in the other.

<a id="guide-users"></a>

## App users

The people who sign in to your apps. They are not SereniBase members: an app account doesn’t open this workspace, only the apps you connect to it.

| Status | Meaning |
| --- | --- |
| Active | Can sign in |
| Pending | Invited or just signed up. Can’t sign in until they confirm |
| Blocked | Can’t sign in |

### What you can do for a user

| Action | What it does | Works on |
| --- | --- | --- |
| Edit | Name, email and profile. They sign in with the new email from then on | Every base |
| Roles | What they may do. The rules of each base say what a role allows there | Every base, or one base |
| Apps | Which apps they may use. Counts when App access is not Every app | Each app |
| Sign out everywhere | Ends their login on every device. They can sign in again | Every base |
| Send password reset | Emails a link to choose a new password | Every base |
| Send invite or verification again | Emails a new link | Every base |
| Activate | Lets a pending user sign in without the email | Every base |
| Block | Signs them out and stops them from signing in, until you unblock them | Every base |
| Delete | Removes the account for good. Records they created stay | Every base |

### Add someone

1. Open **App users** and select **Add user**.
2. Choose **Invite by email** to let them choose their own password, or **Set a password** to choose it for them. They get a welcome email without the password, so give it to them yourself.
3. Fill in their email address and choose their roles.
4. Select **Send invite** or **Add user**.
5. To add up to 50 people at once, choose **Several users** and paste their emails, separated by commas. They all get the same roles, and you see what happened to each email.

### Help someone who can’t sign in

1. Search for their email address and select their row.
2. Look at their status. If it is **Pending**, send the email again or activate them. The panel also tells you if the last email could not be sent.
3. If they forgot their password, select **Send password reset**.

### Example

An employee leaves the company. Block their account: they are signed out on every device and can’t sign in again, but their account is kept.

### Manage users from your server

Needs **User management API** on Overview, and a secret key with **Can manage app users**. Never call this from a frontend.

**Backend (Node.js)**

```js
import { server } from './serenibase-server.js'

// Invite someone and give them a role. Send a password instead of invite to choose it for them
export async function addUser(email, role) {
  // Never pass on a role that the browser sends without checking it
  if (!['buyer', 'seller'].includes(role)) throw new Error('Unknown role')
  return (await server('/users', { method: 'POST', body: { email, invite: true, roles: [role] } })).data
}

// The full list of roles on this base. [] takes them all away
export const setRoles = (userId, roles) => server(`/users/${userId}/roles`, { method: 'PUT', body: { roles } })

// Blocks the account on EVERY base of the workspace
export const block = (userId) => server(`/users/${userId}/block`, { method: 'POST' })

// Every active user with a role on this base. A page can be short or empty: go on until there is no cursor
export async function activeUsers() {
  const users = []
  let cursor = null
  do {
    const query = new URLSearchParams({ status: 'active', limit: '100', ...(cursor && { cursor }) })
    const { data, meta } = await server(`/users?${query}`)
    users.push(...data)
    cursor = meta.next_cursor
  } while (cursor)
  return users
}
```

**Backend (Python)**

```python
from serenibase_server import server

# Invite someone and give them a role
user = server("POST", "/users", json={"email": "asha@example.com", "invite": True, "roles": ["buyer"]})["data"]

# The full list of roles on this base. [] takes them all away
server("PUT", f"/users/{user['id']}/roles", json={"roles": ["seller"]})
```

### Let users change their own profile and password

Uses **serenibase.js** from Connect a frontend. Users can’t change their email themselves yet: you do that on App users.

**Frontend (JavaScript)**

```js
import { api, changePassword } from './serenibase.js'

// Only what you send changes. Attributes are lists
export const saveProfile = (first_name, company) =>
  api('/auth/profile', { method: 'PATCH', body: { first_name, attributes: { company: [company] } } })

export async function onChangePassword(current, next) {
  try {
    await changePassword(current, next)
    return 'Password changed. Other devices were logged out.'
  } catch (e) {
    if (e.code === 'invalid_credentials') return 'Your current password is wrong.'
    if (e.code === 'password_policy_violation') return e.message // names the rule, such as the minimum length
    throw e
  }
}
```

### Show who is logged in

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

const { data: me } = await api('/auth/userinfo')
console.log(me.sub, me.email, me.email_verified) // sub is the user's ID
```

### Good to know

- An account works for **every base in the workspace**. Blocking or deleting someone affects all your apps.
- Roles you choose in the workspace’s Developer are given in every base. Your own server gives roles in one base only.
- What a role allows can differ: the rules are set for each base.
- Before you send an email with a link, the panel shows the address it opens. With several apps, choose the right one under **Links in emails open**.
- If you are not sure, block a user instead of deleting them. You can unblock them later.

### Common questions

**What does the “Email verified” column mean?**

Whether the email address is confirmed. It doesn’t stop anyone: an **Active** user can sign in either way. Users you add with a password count as verified, unless you turn off **Mark added users as verified** in Login settings › Emails.

**Can users change their own name and password?**

Yes, if your app has a page for it: see the code above. A new password logs them out on every other device. Their email can only be changed by you.

**Can my own server add users and give them a role?**

Yes. Turn on **User management API** on Overview, then create a secret key with **Can manage app users**. Your server can then add users with a role, list them, change their roles and block them. The person who builds your app finds the details in API reference.

**Can people choose their own role when they sign up?**

No, or anyone could make themselves an admin. New users get the roles you choose on **Roles & rules** with **New users get this role**. If people must choose, for example buyer or seller, your own server checks the choice and adds them with that role.

<a id="guide-test"></a>

## Test as user

Check what a visitor or a particular user may do, without logging in as them.

### When you need it

- You changed a rule and want to be sure it works.
- A user says they can’t see something.
- Your app is about to go live.

### Run a test

1. Open **Test as user** in the workspace’s Developer, choose the base, then **Anonymous** or a user.
2. Choose a table, then **Read** or **Write**.
3. Select **Run test**.
4. If the answer is **Allowed**, you see which role allows it and, for Read, the first rows. If it is **Denied**, you see which rules would allow it.

### Example

Before launch, test Anonymous with Read on every table that holds personal data. Each answer should be Denied.

### Test rules automatically

The same check as a command, to run before each release. It asks for a private table the way a visitor would, and must be refused.

**cURL**

```bash
status=$(curl -s -o /dev/null -w "%{http_code}" "https://your-serenibase-server/api/v1/bs_…/tables/Orders/records?limit=1" \
  -H "X-Api-Key: pk_live_…")
if [ "$status" = "403" ]; then
  echo "Good: visitors can't read Orders"
else
  echo "Check the rules of Orders: got $status"
  exit 1
fi
```

### Good to know

- With an **Own** rule, Allowed means: for the records this user created. The rows shown below the answer are the ones they would see.
- The test doesn’t use an API key. If your app is refused although the test says Allowed, check the key and see Fix a problem.

### Common questions

**Does a Write test change my data?**

No. It only checks the rules.

<a id="guide-logs"></a>

## Logs & usage

See how much your apps use this base and which requests failed. **Logs & usage** has the totals and recent requests. **Request log**, also in the menu, shows each request in full detail.

| Number | Meaning | What to do |
| --- | --- | --- |
| 200 or 201 | It worked | Nothing |
| 401 | The API key is missing or wrong, or the login has expired | Check the key on API keys, or sign in again |
| 403 | The key or the rules don’t allow it | Check Roles & rules |
| 404 | The table or record doesn’t exist | Check if it was renamed or deleted |
| 422 | The data doesn’t fit, such as text in a number field | Correct the value |
| 429 | Too many requests in a short time | Wait a moment and try again |
| 500 or higher | Something went wrong on the server | Try again. If it keeps happening, send the request ID to support |

### Filters

| Filter | What it shows |
| --- | --- |
| Time range | Last hour, last 24 hours or last 7 days |
| Outcome | All requests, denied (403), server errors (500) or everything at error level |
| Method | GET reads, POST adds, PATCH and PUT change, DELETE deletes |
| Table | Requests for one table |
| Search | Any text, such as a request ID. Press Enter to search |

### Find out why something failed

1. Open **Logs & usage** and choose a time range that includes the problem.
2. Narrow the list by outcome or table.
3. Select the request. You see what went wrong and often a suggestion to fix it.
4. If you need help, copy the **request ID** and send it along.

### Find a request from your code

Every answer has a request ID. Save it with your own error reports, then search for it on Logs & usage.

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

try {
  await api('/tables/Orders/records', { method: 'POST', body: { fields: { Price: 'a lot' } } })
} catch (e) {
  console.error(e.status, e.code, e.message, e.requestId)
  e.details?.forEach((d) => console.error(d.field, d.issue)) // which field is wrong, and why
}
```

**Backend (Node.js)**

```js
import { randomUUID } from 'node:crypto'
import { server } from './serenibase-server.js'

// Or choose the ID yourself, to follow one job through both systems. Letters, digits, - and _, up to 64
const id = `import-${randomUUID()}`
await server('/tables/Products/records?limit=1', { headers: { 'X-Request-Id': id } })
console.log('Search for', id)
```

### Good to know

- A few 403s are normal: the rules are doing their job. A sudden rise can mean that a rule was changed by mistake.
- Requests are kept for 14 days, unless the administrator of your server chose otherwise.
- For failed requests the log can also hold the data that was sent. Passwords, tokens and keys are hidden, but other personal data is not.

### Common questions

**My request isn’t in the list. Why?**

New requests show up after a few seconds. Refresh the list, and check that the time range is long enough.

<a id="guide-storage"></a>

## Storage API

Let your apps upload and download files, such as photos or invoices. Files are kept in folders, and each folder has its own rules.

### Settings

| Setting | Default | What it does |
| --- | --- | --- |
| Storage API | Off | Off: apps can’t use files. Files already stored are kept |
| Upload files | On | Apps may add and replace files |
| Download files | On | Apps may list and download files |
| Delete files | Off | Apps may delete files |
| Largest file | 10 MB | The largest file an app may upload, 1 to 32 MB |
| Allowed file types | Any type | MIME types such as image/png or application/pdf, or image/* for every image |
| Folders | None | Up to 40 characters: lower-case letters, digits, - and _. Each folder has its own rules |
| Public (on a folder) | Off | On: anyone can open the folder’s files without a key or login. Use it only for files everyone may see, such as logos |

### Prepare a folder

1. Open **Storage API** and turn it on.
2. Choose if apps may upload, download and delete files, and set the largest file size.
3. Select **Save changes**.
4. Under **Folders**, add a folder, such as “invoices”.
5. Select **Folder rules** to choose who may download from it and upload to it.

### Upload, show and delete files

Send the file itself as the body, not a form. The path after the folder is yours to choose, such as **2026/photo.png**.

**Frontend (JavaScript)**

```js
import { api } from './serenibase.js'

const address = (folder, path) => `/storage/${folder}/${path.split('/').map(encodeURIComponent).join('/')}`

// file comes from <input type="file">. The same path again replaces the file
export const upload = (folder, path, file) => api(address(folder, path), { method: 'PUT', body: file })

// An <img> can't send the key, so ask for a link. It works for up to an hour: save the path, not the link.
// Files in a public folder always have a url, which doesn't expire
export async function showImage(img, folder, path) {
  const { data } = await api(`${address(folder, path)}?link=true`)
  img.src = data.url
}

// Attach an uploaded file to a record. The list replaces the field, so send the files it has too.
// uploaded is the data that upload() answered with
export const attach = (table, id, field, files, uploaded) =>
  api(`/tables/${encodeURIComponent(table)}/records/${id}`, { method: 'PATCH', body: { fields: { [field]: [...files, uploaded] } } })

export const list = (folder, prefix = '') => api(`/storage/${folder}?${new URLSearchParams({ prefix, limit: '50' })}`)
export const remove = (folder, path) => api(address(folder, path), { method: 'DELETE' })
```

**Backend (Python)**

```python
from serenibase_server import BASE_URL, http, server

# Upload
with open("invoice-1042.pdf", "rb") as f:
    server("PUT", "/storage/invoices/2026/invoice-1042.pdf", data=f)

# Download
res = http.get(f"{BASE_URL}/storage/invoices/2026/invoice-1042.pdf", timeout=60)
res.raise_for_status()
with open("copy.pdf", "wb") as f:
    f.write(res.content)
```

**cURL**

```bash
curl -X PUT "https://your-serenibase-server/api/v1/bs_…/storage/invoices/2026/invoice-1042.pdf" \
  -H "X-Api-Key: $SERENIBASE_SECRET_KEY" --data-binary @invoice-1042.pdf

curl "https://your-serenibase-server/api/v1/bs_…/storage/invoices?prefix=2026/" -H "X-Api-Key: $SERENIBASE_SECRET_KEY"
```

### Good to know

- A file can be up to 32 MB. Every file is checked for viruses before it is stored.
- Everyone who has or guesses the address can open a file in a public folder. The folder rules then only cover listing, uploading and deleting.
- A link made with **link=true** opens the file for anyone who has it, for up to an hour.
- The switches count for secret keys too. A secret key only skips the folder rules.
- The type of a file is read from its content, so renaming a file doesn’t get it past the allowed types.
- There are no public links to files: every download needs a key and, depending on the rules, a login.
- With a rule for **Own** files, a user sees and changes only the files they uploaded.
- Deleting a folder that has files asks a second time, and then deletes the files for good.
- Folder names use lower-case letters, digits, - and _.

<a id="guide-frontend"></a>

## Connect a frontend

For the person who builds your website or mobile app. A frontend runs on the user’s own device, so it uses the **public key** and Roles & rules protect the data.

| You need | Where to find it |
| --- | --- |
| Base URL | Base › Overview |
| Public key (pk_) | Base › API keys |
| Names of tables and fields | Base › API reference, or the tables themselves. Upper and lower case count |
| A redirect address, if people sign up, are invited or reset passwords | Workspace › Login settings › Redirects & origins |

### 1. Add the helper file

Save this as **serenibase.js**. It sends the key and the login with every request, renews the login in the background, waits when there are too many requests and turns refusals into errors. The other samples of this guide use it.

**serenibase.js**

```js
// serenibase.js: the only file that knows the address, the key and the login
const BASE_URL = 'https://your-serenibase-server/api/v1/bs_…'
const PUBLIC_KEY = 'pk_live_…' // a public key (pk_), never a secret key

// The access token is only in memory. The refresh token stays until the tab is closed, so a reload keeps the login
let accessToken = null
let refreshToken = sessionStorage.getItem('refresh_token')
export const isLoggedIn = () => refreshToken !== null

function saveSession(tokens) {
  accessToken = tokens?.access_token ?? null
  refreshToken = tokens?.refresh_token ?? null
  if (refreshToken) sessionStorage.setItem('refresh_token', refreshToken)
  else sessionStorage.removeItem('refresh_token')
}

const wait = (seconds) => new Promise((done) => setTimeout(done, seconds * 1000))

async function send(path, { method = 'GET', body, headers } = {}) {
  const isFile = body instanceof Blob
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(BASE_URL + path, {
      method,
      headers: {
        'X-Api-Key': PUBLIC_KEY,
        ...(accessToken && { Authorization: `Bearer ${accessToken}` }),
        ...(body && !isFile && { 'Content-Type': 'application/json' }),
        ...headers,
      },
      body: body && !isFile ? JSON.stringify(body) : body,
    })
    // Too many requests: wait as long as the server says, but don't let the user wait for more than 10 seconds
    const seconds = Number(res.headers.get('Retry-After') ?? 1)
    if (res.status !== 429 || attempt === 3 || seconds > 10) return res
    await wait(seconds)
  }
}

// An Error with status, code, details and requestId. A proxy can answer with a web page, so the answer may not be JSON
async function toError(res) {
  const answer = await res.json().catch(() => null)
  const error = answer?.error
  return Object.assign(new Error(error?.message ?? `The server answered ${res.status}. Try again.`), {
    status: res.status, code: error?.code ?? 'unknown', details: error?.details, requestId: answer?.meta?.request_id,
  })
}

// The access token is short-lived: get a new one, once, even when many requests need it together
let refreshing = null
function refresh() {
  refreshing ??= (async () => {
    accessToken = null
    const res = await send('/auth/refresh', { method: 'POST', body: { refresh_token: refreshToken } })
    if (res.ok) saveSession((await res.json()).data)
    else if (res.status < 429) saveSession(null) // the login has ended: ask the user to log in again
    else throw await toError(res) // the server is busy: the login stays
    return res.ok
  })().finally(() => { refreshing = null })
  return refreshing
}

// One request. Returns the response, or throws the Error of toError
export async function request(path, options) {
  if (refreshToken && !accessToken) await refresh() // after a reload
  let res = await send(path, options)
  if (res.status === 401 && accessToken) {
    const error = await toError(res.clone())
    if (error.code === 'invalid_token' && (await refresh())) res = await send(path, options)
  }
  if (!res.ok) throw await toError(res)
  return res
}

// The same, for answers in JSON: { data, meta }
export async function api(path, options) {
  const res = await request(path, options)
  return res.json().catch(() => { throw new Error('The answer was not JSON. Check the address in BASE_URL.') })
}

export async function login(email, password) {
  saveSession(null)
  const { data } = await api('/auth/login', { method: 'POST', body: { email, password } })
  saveSession(data)
}

// Logs the user out on every other device too, and keeps this one logged in
export async function changePassword(current_password, new_password) {
  const { data } = await api('/auth/change-password', { method: 'POST', body: { current_password, new_password } })
  saveSession(data)
}

export async function logout() {
  const refresh_token = refreshToken
  saveSession(null)
  if (refresh_token) await send('/auth/logout', { method: 'POST', body: { refresh_token } })
}
```

### 2. Log in and out

Skip this if your app has no login: its requests then count as Anonymous.

**JavaScript**

```js
import { login, logout } from './serenibase.js'

document.querySelector('#login').addEventListener('submit', async (event) => {
  event.preventDefault()
  const form = new FormData(event.target)
  try {
    await login(form.get('email'), form.get('password'))
    location.href = '/orders'
  } catch (e) {
    document.querySelector('#message').textContent =
      e.code === 'invalid_credentials' ? 'Wrong email or password.' : e.message
  }
})

document.querySelector('#logout').addEventListener('click', logout)
```

### 3. Read and save records

Use the names of your own tables and fields: here the table is **Orders**.

**JavaScript**

```js
import { api } from './serenibase.js'

// Read: open orders of 100 and up, newest first
const query = new URLSearchParams({
  'filter[Status]': 'Open',
  'filter[Price][gte]': '100',
  sort: '-created_at',
  limit: '20',
})
const page = await api(`/tables/Orders/records?${query}`)
page.data.forEach((order) => console.log(order.id, order.fields.Name))

// The next page: the same request with the cursor of this one
if (page.meta.has_more) {
  query.set('cursor', page.meta.next_cursor)
  const next = await api(`/tables/Orders/records?${query}`)
  console.log(next.data.length, 'more')
}

// Create, change and delete
const { data: order } = await api('/tables/Orders/records', {
  method: 'POST',
  body: { fields: { Name: 'Asha', Price: 499 } },
  headers: { 'Idempotency-Key': crypto.randomUUID() }, // send the same one again when you retry
})
await api(`/tables/Orders/records/${order.id}`, { method: 'PATCH', body: { fields: { Price: 549 } } })
await api(`/tables/Orders/records/${order.id}`, { method: 'DELETE' })
```

**React**

```js
import { useEffect, useState } from 'react'
import { api } from './serenibase.js'

export function Orders() {
  const [orders, setOrders] = useState([])
  const [error, setError] = useState(null)

  useEffect(() => {
    let current = true
    api('/tables/Orders/records?limit=20')
      .then(({ data }) => current && setOrders(data))
      .catch((e) => current && setError(e))
    return () => { current = false }
  }, [])

  if (error) return <p role="alert">{error.message}</p>
  return (
    <ul>
      {orders.map((order) => <li key={order.id}>{order.fields.Name}</li>)}
    </ul>
  )
}
```

### Good to know

- Never put a secret key in a frontend, also not in a build setting such as VITE_ or NEXT_PUBLIC_. Everyone can read it there.
- Hiding a button is not protection. What users may do is decided by Roles & rules, so test those.
- The helper keeps the access token in memory, and the refresh token until the tab is closed. Don’t put them in localStorage, where a harmful script finds them long after. Every script on your page can still use the login while the page is open, so only load scripts you trust.
- Tables and fields can also be named by ID (tbl_… and fld_…). Use IDs if your app must keep working when someone renames a table.
- Server-side code of Next.js, Nuxt and the like is a backend: see Connect a backend.

### Common questions

**Is there a ready-made library?**

Yes, for JavaScript and TypeScript: **@serenibase/js**. It signs users in, renews their login, and reads and saves records and files, so you don’t need the helper file on this page. Its documentation is under **SDK** on the Documentation screen, and at **/guide/sdk** on this server.

**Does the browser block the requests (CORS)?**

No, as long as **Allowed origins** in Login settings is empty. If your app’s address isn’t on that list, the answer is a 403 that says so: add it, and http://localhost:3000 or whichever address you develop on.

**Can I use this in React Native or Flutter?**

Yes, with the same requests. Keep the refresh token in the phone’s secure storage instead of sessionStorage.

**Where are all the filters, operators and field types?**

In **API reference**, in the menu of the base, with an example of each.

<a id="guide-backend"></a>

## Connect a backend

For the person who builds your own server, or connects another system such as billing software. A backend uses a **secret key**, which reads and changes every record.

### When you need it

- A program runs without a user, such as a nightly import.
- Something must not happen in the browser, such as a payment or a price calculation.
- You want to add app users or change tables from your own system.

| You need | Where to find it |
| --- | --- |
| Base URL | Base › Overview |
| Secret key (sk_) | Base › API keys. Shown once, when you create it |
| User management API or Base management API, only if you use them | Base › Overview, and the matching permission on the key |

### 1. Add the helper file

It sends the secret key, waits when there are too many requests and reads long tables page by page. For any other language, send the same requests: they are plain HTTP and JSON.

**Node.js**

```js
// serenibase-server.js: Node.js 18 or newer. Run it on your server only
const BASE_URL = 'https://your-serenibase-server/api/v1/bs_…'
const SECRET_KEY = process.env.SERENIBASE_SECRET_KEY // sk_live_…, from your server's settings

const wait = (seconds) => new Promise((done) => setTimeout(done, seconds * 1000))

export async function server(path, { method = 'GET', body, headers } = {}) {
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(BASE_URL + path, {
      method,
      headers: {
        'X-Api-Key': SECRET_KEY,
        ...(body && { 'Content-Type': 'application/json' }),
        ...headers,
      },
      body: body && JSON.stringify(body),
    })
    // Too many requests: the server says how long to wait
    if (res.status === 429 && attempt < 4) {
      await wait(Number(res.headers.get('Retry-After') ?? 1))
      continue
    }
    // A proxy in between can answer with a web page instead of JSON
    const answer = await res.json().catch(() => null)
    if (!res.ok || !answer) {
      const { code = 'unknown', message = `The server answered ${res.status}`, details } = answer?.error ?? {}
      throw Object.assign(new Error(message), { status: res.status, code, details, requestId: answer?.meta?.request_id })
    }
    return answer // { data, meta }
  }
}

// Every record of a table, page by page
export async function* allRecords(table) {
  let cursor = null
  do {
    const query = new URLSearchParams({ limit: '200', ...(cursor && { cursor }) })
    const { data, meta } = await server(`/tables/${encodeURIComponent(table)}/records?${query}`)
    yield* data
    cursor = meta.next_cursor
  } while (cursor)
}
```

**Python**

```python
# serenibase_server.py: needs "pip install requests". Run it on your server only
import os
import time
from urllib.parse import quote

import requests

BASE_URL = "https://your-serenibase-server/api/v1/bs_…"
http = requests.Session()
http.headers["X-Api-Key"] = os.environ["SERENIBASE_SECRET_KEY"]  # sk_live_...


def server(method, path, **options):
    for attempt in range(4):
        res = http.request(method, BASE_URL + path, timeout=30, **options)
        if res.status_code != 429:
            break
        time.sleep(int(res.headers.get("Retry-After", "1")))  # too many requests
    try:
        answer = res.json()
    except ValueError:  # a proxy in between can answer with a web page
        raise RuntimeError(f"The server answered {res.status_code}, not JSON") from None
    if not res.ok:
        error = answer["error"]
        raise RuntimeError(f"{error['code']}: {error['message']} ({answer['meta']['request_id']})")
    return answer  # {"data": ..., "meta": ...}


def all_records(table):
    cursor = None
    while True:
        params = {"limit": 200, **({"cursor": cursor} if cursor else {})}
        answer = server("GET", f"/tables/{quote(table, safe='')}/records", params=params)
        yield from answer["data"]
        cursor = answer["meta"].get("next_cursor")
        if not cursor:
            return
```

### 2. Read and write records

**Node.js**

```js
import { server, allRecords } from './serenibase-server.js'

// Read a whole table
for await (const product of allRecords('Products')) {
  console.log(product.fields.Name)
}

// Add many records: at most 100 in one request, all or nothing
await server('/tables/Orders/records', {
  method: 'POST',
  headers: { 'Idempotency-Key': 'import-2026-11-04-part-1' }, // safe to send again
  body: { records: [{ fields: { Name: 'Ravi' } }, { fields: { Name: 'Meera' } }] },
})
```

**Python**

```python
from serenibase_server import server, all_records

# Read a whole table
for product in all_records("Products"):
    print(product["fields"]["Name"])

# Add many records: at most 100 in one request, all or nothing
server(
    "POST",
    "/tables/Orders/records",
    headers={"Idempotency-Key": "import-2026-11-04-part-1"},  # safe to send again
    json={"records": [{"fields": {"Name": "Ravi"}}, {"fields": {"Name": "Meera"}}]},
)
```

### 3. Let your app call your own backend

For work that must not happen in the browser, such as a payment. Your app sends its user’s access token to your backend, which asks SereniBase whose it is.

**Node.js (Express)**

```js
import express from 'express'
import { server } from './serenibase-server.js'

const app = express()
app.use(express.json())

// Who is calling? Your app sends its user's access token along; SereniBase says whose it is
async function requireUser(req, res, next) {
  const authorization = req.get('Authorization')
  if (!authorization) return res.status(401).json({ message: 'Log in first.' })
  try {
    req.user = (await server('/auth/userinfo', { headers: { Authorization: authorization } })).data
  } catch (e) {
    return res.status(e.status === 401 ? 401 : 503).json({ message: e.message })
  }
  next()
}

app.post('/orders', requireUser, async (req, res, next) => {
  try {
    // The secret key skips Roles & rules, so your server decides what is allowed.
    // Never copy req.body as it is: set the price and the customer here
    const { data } = await server('/tables/Orders/records', {
      method: 'POST',
      body: { fields: { Name: req.user.email, Price: 499 } },
    })
    res.status(201).json({ id: data.id })
  } catch (e) {
    next(e)
  }
})

app.listen(3000)
```

### Good to know

- Keep the secret key in your server’s environment settings or a secrets manager, not in your code or Git.
- Rules don’t limit a secret key. Check on your server what each person may do before you read or save something for them.
- Requests that add records can be sent again safely with an **Idempotency-Key**. It is remembered for 24 hours.
- A bulk request saves all of its records or none, and takes up to 100. Links are saved together with their records.

### Common questions

**Is there a ready-made library?**

Yes, for JavaScript and TypeScript: **@serenibase/js**. It runs in Node.js too, and repeats a request only when nothing can be saved twice. Its documentation is under **SDK** on the Documentation screen, and at **/guide/sdk** on this server.

**Can SereniBase call my server when a record changes?**

Not yet. Ask for the changes from time to time instead: see **Lists, search and paging**.

**Can I generate a client for another language?**

Yes. Download the **OpenAPI spec** on Documentation and use it with a generator for your language. There is a Postman collection too.

<a id="guide-fix"></a>

## Fix a problem

What the most common errors mean and how to solve them. Each error has a code, which your app builder sees and which is also on Logs & usage.

| Error | Number | What to do |
| --- | --- | --- |
| unauthorized | 401 | The API key is missing, revoked, expired or from another base. Check it on API keys |
| invalid_token | 401 | The login has expired. The app must renew it, or the user signs in again |
| invalid_credentials | 401 | Wrong email or password. After several wrong passwords the account is locked for a while, and the right password gives this too: wait, or send a password reset |
| forbidden | 403 | The rules don’t allow it: select the request on Logs & usage to see which rule is missing. If the message names a website, add it to Allowed origins. If it names app login, turn it on in the workspace’s Developer |
| redirect_not_allowed | 400 | The app asked for an address that isn’t saved. Add it in Login settings, exactly as the app sends it |
| invalid_one_time_token | 400 | The email link was used already or has expired. Send a new one |
| password_policy_violation | 400 | The new password is too weak. The message names the rule |
| account_setup_incomplete | 403 | The user didn’t confirm their email or choose a password yet. Send the email again |
| user_disabled | 401 or 403 | The user is blocked. Unblock them on App users |
| record_changed | 409 | Someone else changed the record in the meantime. The app reads it again and repeats the change |
| app_access_required | 403 | The user may not use this app. Give access on App users, or change App access |
| feature_disabled | 403 | The Storage API, Base management API or User management API is off, or one of the storage switches |
| signup_disabled | 403 | Let people sign up is off in Login settings |
| not_found | 404 | The table or record was renamed or deleted, the API is off, or the record isn’t the user’s own |
| no_redirect_address | 409 | Add a redirect address in Login settings › Redirects & origins |
| user_exists | 409 | There is already an account with this email, maybe from another base. Give it a role instead |
| payload_too_large | 413 | More than 100 records in one request, or the file is over the largest size |
| validation_failed | 422 | A value doesn’t fit its field. The details name the field. For files: the type isn’t allowed, or a virus was found |
| rate_limited | 429 | Too many requests. Wait as long as the answer says in Retry-After |
| query_timeout | 503 | A search took over 10 seconds. Ask for fewer records or a narrower filter |
| unavailable | 503 | A service is busy or down for a moment. Try again. If it stays, tell your administrator |

### Limits

| What | Limit |
| --- | --- |
| Requests from a visitor who isn’t logged in | 60 a minute for each internet address, unless your administrator changed it |
| Requests from a logged-in user | 120 a minute, unless your administrator changed it |
| Requests with a secret key | 600 a minute for each key, unless your administrator changed it |
| Sign-ins, sign-ups and email requests | 20 a minute for each base and internet address |
| Records in one answer | 50, or up to 200 when the app asks for it |
| Records saved in one request | 100 |
| Conditions in one filter | 50 |
| Tables in one base | 200 |
| Fields in one table | 200 |
| File size | 10 MB, or up to 32 MB |
| Time for one search | 10 seconds |

### An app user sees no data

1. Run **Test as user** with this user and the table.
2. If it says **Denied**, set a rule for one of their roles, or give them a role that has one.
3. If it says **Allowed** but shows no rows, the rule is probably **Own** and the records have no owner. See Roles & rules.
4. If the test is fine, look up the request on **Logs & usage**. A 401 means that the key or the login is the problem, not the rules.

### An email doesn’t arrive

1. Ask them to check their spam folder.
2. Open the user on **App users**. It shows if the last email is waiting, was sent or failed.
3. Check that the base has a redirect address. Without one, emails with a link aren’t sent.
4. Send it again. If it fails, ask the administrator of your SereniBase server to check the email settings.

### Check before you go live

1. Follow the guide **Go live**. The most important checks:
2. Test **Anonymous** with Read and Write on every table with personal data. Each answer should be Denied.
3. Make sure that no secret key is in your website or app.
4. Add the redirect address of the live app, not of a test version, as the first one. Then try sign-up and password reset with a real email address.
5. Turn off **Base management API** and **User management API** if no server uses them.
6. Revoke keys that you made for testing.

<a id="guide-words"></a>

## Words explained

The technical words you meet in the Developer section, in plain language.

| Word | Meaning |
| --- | --- |
| Access token | A temporary pass an app gets when a user logs in. It shows who the user is |
| Anonymous | Someone who uses your app without logging in |
| API | The way one program asks another for data |
| API key | The entry pass that an app or server shows with every request |
| App access | The setting that says which users may use which app |
| Backend | The part of an app that runs on a server, where users can’t see it |
| App login | The service that lets people sign up and sign in to your apps |
| Base management API | A switch on Overview for programs that create, change and delete tables and fields, not only records |
| Base URL | The web address where apps reach this base |
| Environment setting | A value kept on a server outside the code, such as a secret key |
| Frontend | The part of an app that users see, in their browser or on their phone |
| Header | A labelled line sent along with a request. The API key travels in one called X-Api-Key |
| Origin | The address of a website without the page, such as https://app.example.com |
| One-time token | The code in an email link. It works once and only for a limited time |
| Owner of a record | The app user it belongs to: who created it, or who an owner or your server chose. Rules with Own use it |
| Public key | An API key that others may see. The rules limit what it can do |
| Redirect address | The page of your app that a link in an email opens |
| Request | One question or instruction from an app, such as “show me the products” |
| Request ID | The number of one request. Support uses it to find what happened |
| Revoke | Stop a key for good |
| Role | A group of users with the same rights |
| Schema | The structure of your data: the tables and fields, not the records in them |
| Secret key | An API key with full access to the data. For your own server only |
| Server | A computer you control that runs programs in the background, out of sight of users |
