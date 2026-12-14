-- Each machine's newest report from Tender's agent-tooling reader, kept
-- whole. A machine is the device its certificate names.
CREATE TABLE machines (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  person TEXT NOT NULL,
  serial TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  cert_not_after TIMESTAMPTZ NOT NULL,
  os TEXT NOT NULL,
  scanned_at TIMESTAMPTZ NOT NULL,
  received_at TIMESTAMPTZ NOT NULL,
  report JSONB NOT NULL
);
CREATE INDEX machines_person ON machines (lower(person));
