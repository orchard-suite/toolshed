// Package keep makes a machine match its person's tools. Tender runs it
// every few minutes: it asks Toolshed which tools the person holds, takes
// the files of the ones that are missing, and takes away the ones that
// are not theirs any more.
//
// It installs only what a list names, and only a list signed by the
// estate's own key: Toolshed hands the list over and cannot change it.
// Each file is checked against the digest the list gives it. A machine
// that cannot reach Toolshed keeps what it has.
//
// It needs nothing beyond the standard library.
package keep
