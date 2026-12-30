-- What administrators gave and took, one tool at a time. grants is the
-- list as it stands, one row, and serial rises with every change; presses
-- is every change ever made to it, by whom and when, and is never edited.
CREATE TABLE grants (
  one BOOLEAN PRIMARY KEY DEFAULT true CHECK (one),
  serial BIGINT NOT NULL,
  list JSONB NOT NULL
);
INSERT INTO grants (serial, list) VALUES (0, '{"given": [], "taken": []}');

-- A change that waits for a second yes, asked in the estate's approvals.
CREATE TABLE asks (
  id TEXT PRIMARY KEY,
  asked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  asked_by TEXT NOT NULL,
  why TEXT NOT NULL,
  changes JSONB NOT NULL,
  reasons JSONB NOT NULL,
  state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'done', 'declined', 'withdrawn', 'failed')),
  run TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  decided_at TIMESTAMPTZ,
  decided_by TEXT NOT NULL DEFAULT ''
);
CREATE INDEX asks_waiting ON asks (asked_at) WHERE state = 'waiting';

CREATE TABLE presses (
  serial BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at TIMESTAMPTZ NOT NULL DEFAULT now(),
  by TEXT NOT NULL,
  why TEXT NOT NULL,
  person TEXT NOT NULL DEFAULT '',
  grp TEXT NOT NULL DEFAULT '',
  grp_name TEXT NOT NULL DEFAULT '',
  tool TEXT NOT NULL DEFAULT '',
  shelf TEXT NOT NULL DEFAULT '',
  give BOOLEAN NOT NULL,
  ask TEXT REFERENCES asks (id),
  CHECK ((person = '') <> (grp = '')),
  CHECK (tool <> '' OR shelf <> '')
);
CREATE INDEX presses_person ON presses (person, serial) WHERE person <> '';
CREATE INDEX presses_grp ON presses (grp, serial) WHERE grp <> '';

CREATE FUNCTION presses_stay() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'presses are only ever added';
END $$;
CREATE TRIGGER presses_stay BEFORE UPDATE OR DELETE OR TRUNCATE ON presses
  FOR EACH STATEMENT EXECUTE FUNCTION presses_stay();

-- Which of the shed's groups each person was in when last read, so a
-- change of department is seen, and what each such change gave and took.
CREATE TABLE belongs (
  person TEXT PRIMARY KEY,
  groups JSONB NOT NULL,
  read_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE moves (
  serial BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at TIMESTAMPTZ NOT NULL DEFAULT now(),
  person TEXT NOT NULL,
  gained JSONB NOT NULL,
  lost JSONB NOT NULL
);

-- When Tender on each machine last asked for its person's tools, and the
-- list it holds them from: a machine here follows a press by itself.
CREATE TABLE keepers (
  machine TEXT PRIMARY KEY,
  person TEXT NOT NULL,
  asked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  list BIGINT NOT NULL
);
CREATE INDEX keepers_person ON keepers (lower(person));
