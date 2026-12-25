package integration_test

// emptySessions clears every session, for the scenarios whose sweep reads the whole table. CASCADE
// takes the tables that reference sessions, so a new one does not break the tests written before it.
const emptySessions = `TRUNCATE session_metadata_unattested, session_reevaluations, session_reevaluation_requests, session_workflow_outbox, sessions CASCADE`
