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

// The statements of CampaignStats, which the plan test EXPLAINs.
const (
	StatsGroupsSQL   = statsGroupsSQL
	StatsLatencySQL  = statsLatencySQL
	StatsSeriesSQL   = statsSeriesSQL
	StatsPeakSQL     = statsPeakSQL
	StatsPeopleSQL   = statsPeopleSQL
	StatsAttemptsSQL = statsAttemptsSQL
	StatsReportsSQL  = statsReportsSQL
)

// ListCampaignsQuery lets the test read the columns of the exact statement
// ListCampaigns runs, with and without a paging cursor.
func ListCampaignsQuery(before bool) string { return listCampaignsQuery(before) }
