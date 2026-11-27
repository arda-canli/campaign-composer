package runner

// BuildSeed and SeedDraft let the tests check the seeded brief of a fresh
// conversation without a database.
var BuildSeed = buildSeed

type SeedDraft = seedDraft

// ErrKind lets the tests check what a log line says about an error.
var ErrKind = errKind
