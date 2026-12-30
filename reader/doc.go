// Package reader is Toolshed's agent-tooling reader: it reads what a
// machine really holds for its agents (the agent apps and command lines
// and every copy of each, the plugins and the marketplaces they came
// from, the skills and agents placed outside a plugin, and the MCP
// servers each harness is wired to) and reports it. Tender carries it and
// posts what it reads to Toolshed, which sets it against the machine's
// packs.
//
// The reader only reads; keep, beside it, changes a machine. It needs nothing beyond the standard library, and it
// runs a command line only to ask its version. A report holds names,
// versions, digests, hosts, and the machine's host name. Never a path, a command's arguments, an
// environment value, a header, a URL's path or query, or a file's
// contents.
package reader

// Name is the reader's name, in Tender's settings and in the address a
// member serves it under.
const Name = "toolshed"

// Version is the newest report version Read writes. Version 2 adds the
// machine's host name to version 1.
const Version = 2

// Versions are the report versions Read writes.
var Versions = []int{1, 2}

// MaxItems caps each list in a report, so one machine cannot send an
// unbounded report.
const MaxItems = 2000

// MaxString is the longest string a report holds, in bytes: Tender
// refuses a report with a longer one. Read cuts longer values to fit.
const MaxString = 512
