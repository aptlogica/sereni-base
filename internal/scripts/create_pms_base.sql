-- Creates a "PMS" base with the tables Projects, Tasks, Issues and Comments in one workspace.
-- The workspace is created when there is none with that name.
-- Writes the same rows the app writes when these are made by hand. All or nothing: an error leaves no changes.
--
-- 1. Set the values under "SET THESE".
-- 2. Run the whole file in the SereniBase database (pgAdmin, DBeaver or psql).

DO $pms$
DECLARE
  -- SET THESE ------------------------------------------------
  p_workspace text := 'My Workspace';
  p_email     text := 'you@example.com';
  p_base      text := 'PMS';
  -------------------------------------------------------------
  p_schema    text := 'public';

  -- [title, type, select options (the first one is the default)]
  v_tables jsonb := '[
    {"title": "Projects", "columns": [
      ["Name", "text"],
      ["Description", "longText"],
      ["Status", "select", ["Active", "On hold", "Completed", "Archived"]],
      ["Start date", "date"],
      ["Due date", "date"],
      ["Attachments", "attachment"]]},
    {"title": "Tasks", "columns": [
      ["Title", "text"],
      ["Description", "longText"],
      ["Status", "select", ["To do", "In progress", "In review", "Done"]],
      ["Priority", "select", ["Medium", "Low", "High", "Urgent"]],
      ["Due date", "date"],
      ["Attachments", "attachment"]]},
    {"title": "Issues", "columns": [
      ["Title", "text"],
      ["Description", "longText"],
      ["Type", "select", ["Bug", "Improvement", "Question"]],
      ["Status", "select", ["Open", "In progress", "Resolved", "Closed"]],
      ["Severity", "select", ["Minor", "Major", "Critical"]],
      ["Attachments", "attachment"]]},
    {"title": "Comments", "columns": [
      ["Body", "longText"],
      ["Author name", "text"],
      ["Attachments", "attachment"]]}
  ]';

  -- [parent table, field on the parent (many), child table, field on the child (one)]
  v_links jsonb := '[
    ["Projects", "Tasks",    "Tasks",    "Project"],
    ["Projects", "Issues",   "Issues",   "Project"],
    ["Tasks",    "Issues",   "Issues",   "Task"],
    ["Tasks",    "Comments", "Comments", "Task"],
    ["Issues",   "Comments", "Comments", "Issue"]
  ]';

  v_db_types jsonb  := '{"text": "TEXT", "longText": "TEXT", "select": "TEXT", "date": "DATE", "attachment": "JSONB[]"}';
  v_colors   text[] := ARRAY['#93c5fd', '#6ee7b7', '#fcd34d', '#fca5a5'];

  v_now     timestamp := now() AT TIME ZONE 'UTC';
  v_epoch   text := extract(epoch FROM now())::bigint::text;
  v_user    text;
  v_ws      text;
  v_base    text := gen_random_uuid()::text;
  v_count   int;
  v_model   text;
  v_table   text;
  v_name    text;
  v_col_id  text;
  v_meta    jsonb;
  v_pos     int;
  v_made    jsonb := '{}';   -- table title -> {id, alias, display}
  v_src     jsonb;
  v_tgt     jsonb;
  v_rel     text;
  v_src_col text;
  v_tgt_col text;
  t record;
  c record;
  l record;
BEGIN
  PERFORM set_config('search_path', quote_ident(p_schema) || ', public', true);

  SELECT count(*), min(u.id::text) INTO v_count, v_user FROM users u
   WHERE lower(u.email) = lower(trim(p_email)) AND NOT COALESCE(u.is_deleted, false);
  IF v_count <> 1 THEN
    RAISE EXCEPTION 'Found % users with the email "%", need exactly 1', v_count, p_email;
  END IF;

  SELECT count(*), min(w.id) INTO v_count, v_ws FROM workspaces w
   WHERE lower(trim(w.title)) = lower(trim(p_workspace));
  IF v_count > 1 THEN
    RAISE EXCEPTION 'Found % workspaces named "%", need at most 1', v_count, p_workspace;
  ELSIF v_count = 0 THEN
    IF trim(p_workspace) = '' THEN
      RAISE EXCEPTION 'Set a workspace name';
    END IF;
    v_ws := gen_random_uuid()::text;
    INSERT INTO workspaces (id, title, description, slug, meta, is_default, status, created_by, last_modified_by,
                            created_time, last_modified_time)
    VALUES (v_ws, trim(p_workspace), '',
            replace(lower(trim(p_workspace)), ' ', '_') || '-workspace-' || left(gen_random_uuid()::text, 8),
            '{}', true, '', v_user, v_user, v_now, v_now);
    RAISE NOTICE 'Created workspace "%" (%)', trim(p_workspace), v_ws;
  END IF;

  IF EXISTS (SELECT 1 FROM bases b WHERE b.workspace_id = v_ws AND lower(b.title) = lower(p_base)) THEN
    RAISE EXCEPTION 'The workspace "%" already has a base named "%"', p_workspace, p_base;
  END IF;

  INSERT INTO bases (id, workspace_id, title, description, image, type, config, settings, meta, status, visibility,
                     created_by, last_modified_by, created_time, last_modified_time)
  VALUES (v_base, v_ws, p_base, '', '', 'internal', '{}', '{}', '{}', 'active', 'private', v_user, v_user, v_now, v_now);

  -- Tables with their own columns
  FOR t IN SELECT e.value AS def, e.ordinality AS nr FROM jsonb_array_elements(v_tables) WITH ORDINALITY e LOOP
    v_model := gen_random_uuid()::text;
    v_table := lower(t.def->>'title') || '_' || v_epoch || '_' || left(gen_random_uuid()::text, 4);

    INSERT INTO models (id, base_id, workspace_id, title, description, alias, type, meta, schema, tags, order_index,
                        created_by, last_modified_by, created_time, last_modified_time)
    VALUES (v_model, v_base, v_ws, t.def->>'title', '', v_table, 'table', '{}', p_schema, '', t.nr - 1,
            v_user, v_user, v_now, v_now);

    EXECUTE format('CREATE TABLE %I.%I (id uuid NOT NULL DEFAULT gen_random_uuid() PRIMARY KEY, created_time timestamp,
      last_modified_time timestamp, created_by text, last_modified_by text)', p_schema, v_table);
    -- Keeps link fields right when records are deleted
    PERFORM public.link_install_key_sync(p_schema, v_table);

    INSERT INTO columns (id, model_id, base_id, column_name, title, uidt, description, meta, dt, virtual, system, deleted,
                         order_index, created_by, last_modified_by, created_time, last_modified_time)
    SELECT gen_random_uuid()::text, v_model, v_base, s.name, s.title, s.uidt, '', s.meta::jsonb, s.dt, s.sys, s.sys, false,
           s.ord, v_user, v_user, v_now, v_now
      FROM (VALUES
        ('id', 'Id', 'uuid', '{"idGeneration": {"mode": "auto", "version": "v7"}}', 'UUID', false, 0),
        ('created_time', 'Created Time', 'datetime', '{}', 'TIMESTAMP', true, 2),
        ('last_modified_time', 'Last Modified Time', 'datetime', '{}', 'TIMESTAMP', true, 3),
        ('created_by', 'Created By', 'createdBy', '{}', 'TEXT', true, 4),
        ('last_modified_by', 'Last Modified By', 'lastModifiedBy', '{}', 'TEXT', true, 5)
      ) AS s(name, title, uidt, meta, dt, sys, ord);

    v_pos := 5;
    FOR c IN SELECT e.value->>0 AS title, e.value->>1 AS uidt, e.value->2 AS options, e.ordinality AS nr
               FROM jsonb_array_elements(t.def->'columns') WITH ORDINALITY e LOOP
      v_col_id := gen_random_uuid()::text;
      v_name := replace(lower(c.title), ' ', '_') || '_' || v_epoch || '_' || left(gen_random_uuid()::text, 4);
      v_meta := '{}';
      IF c.uidt = 'select' THEN
        SELECT jsonb_build_object('defaultValue', c.options->>0, 'options',
                 jsonb_agg(jsonb_build_object('option', o.value, 'color', v_colors[1 + (o.ordinality - 1) % 4]) ORDER BY o.ordinality))
          INTO v_meta FROM jsonb_array_elements_text(c.options) WITH ORDINALITY o;
      END IF;
      -- The first column takes the place of the app's Title column, before the system columns
      IF c.nr > 1 THEN v_pos := v_pos + 1; END IF;

      INSERT INTO columns (id, model_id, base_id, column_name, title, uidt, description, meta, dt, virtual, system, deleted,
                           order_index, created_by, last_modified_by, created_time, last_modified_time)
      VALUES (v_col_id, v_model, v_base, v_name, c.title, c.uidt, '', v_meta, v_db_types->>c.uidt, false, false, false,
              CASE WHEN c.nr = 1 THEN 1 ELSE v_pos END, v_user, v_user, v_now, v_now);

      EXECUTE format('ALTER TABLE %I.%I ADD COLUMN %I %s', p_schema, v_table, v_name, v_db_types->>c.uidt);
      IF c.uidt = 'select' THEN
        EXECUTE format('ALTER TABLE %I.%I ALTER COLUMN %I SET DEFAULT %L', p_schema, v_table, v_name, c.options->>0);
      END IF;
      IF c.nr = 1 THEN
        v_made := v_made || jsonb_build_object(t.def->>'title',
          jsonb_build_object('id', v_model, 'alias', v_table, 'display', v_col_id));
      END IF;
    END LOOP;

    INSERT INTO views (id, model_id, base_id, title, alias, description, type, is_default, lock_type, password, public, uuid,
                       meta, order_index, created_by, last_modified_by, created_time, last_modified_time)
    VALUES (gen_random_uuid()::text, v_model, v_base, 'Default Grid View',
            'default_grid_view_' || v_epoch || '_' || left(gen_random_uuid()::text, 4), '', 'grid', false, '', '', false,
            gen_random_uuid()::text, '{}', 0, v_user, v_user, v_now, v_now);
  END LOOP;

  -- Links: one column on each side, and the relation between them
  FOR l IN SELECT e.value->>0 AS parent, e.value->>1 AS many, e.value->>2 AS child, e.value->>3 AS one
             FROM jsonb_array_elements(v_links) WITH ORDINALITY e ORDER BY e.ordinality LOOP
    v_src := v_made->l.parent;
    v_tgt := v_made->l.child;
    v_rel := gen_random_uuid()::text;
    v_src_col := gen_random_uuid()::text;
    v_tgt_col := gen_random_uuid()::text;

    FOR c IN SELECT * FROM (VALUES
        (v_src_col, v_src, v_tgt, l.many, 'source'),
        (v_tgt_col, v_tgt, v_src, l.one,  'target')) AS v(id, own, other, title, side) LOOP
      v_name := lower(c.title) || '_' || v_epoch || '_' || left(gen_random_uuid()::text, 4);
      v_meta := jsonb_build_object(
        'relation', jsonb_build_object('with', c.other->>'id', 'type', 'has-many'),
        'entity_role', c.side, 'relation_id', v_rel, 'display_column_id', c.other->>'display');
      IF c.side = 'source' THEN v_meta := v_meta || '{"is_self_link": false}'; END IF;

      INSERT INTO columns (id, model_id, base_id, column_name, title, uidt, description, meta, dt, virtual, system, deleted,
                           order_index, created_by, last_modified_by, created_time, last_modified_time)
      SELECT c.id, c.own->>'id', v_base, v_name, c.title, 'links', '', v_meta, 'JSONB', false, false, false,
             max(x.order_index) + 1, v_user, v_user, v_now, v_now
        FROM columns x WHERE x.model_id = c.own->>'id';
      EXECUTE format('ALTER TABLE %I.%I ADD COLUMN %I JSONB', p_schema, c.own->>'alias', v_name);
    END LOOP;

    INSERT INTO relations (id, base_id, source_model_id, source_column_id, target_model_id, target_column_id, relation_type,
                           created_time, last_modified_time)
    VALUES (v_rel, v_base, v_src->>'id', v_src_col, v_tgt->>'id', v_tgt_col, 'has-many', v_now, v_now);
  END LOOP;

  RAISE NOTICE 'Created base "%" (%) in workspace "%" for user %', p_base, v_base, p_workspace, v_user;
END
$pms$;
