package store

// CountsQuery lets the plan test EXPLAIN the exact statement CountsByState
// runs, so the test cannot drift from the code.
const CountsQuery = countsQuery

// HasUnfinishedSQL lets the plan test EXPLAIN the exact statement
// HasUnfinishedMessages runs.
const HasUnfinishedSQL = hasUnfinishedSQL

// FailQueuedSQL lets the plan test EXPLAIN the exact statement
// FailQueuedMessages runs.
const FailQueuedSQL = failQueuedSQL

// StuckAcceptedSQL lets the plan test EXPLAIN the exact statement
// StuckAccepted runs.
const StuckAcceptedSQL = stuckAcceptedSQL
