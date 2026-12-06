package tui

// This file used to grade a fixture-name derivation, then a Source seam. Both
// are gone, and what replaced each is recorded here rather than left for
// somebody to wonder about.
//
// The fixture-name derivation went first: amendment A2 replaced it with
// transport.replayKey, which pkg/transport/replay_test.go grades against
// tests/fixtures/replay-keys.json. Keeping a second collision table here would
// have been a third implementation's test.
//
// The Source interface went in phase 1. It was "every read no forge adapter
// owns" -- Jira and Confluence -- and both now have adapters, so the seam had
// no implementation left to be the seam for. Its three tests:
//
//   - TestLiveSourceIssuesTheRequestAndReturnsTheBody graded a type that no
//     longer exists.
//   - TestFixturesAreServedByTheReplaySeam pins amendment A2 and is NOT
//     retired: it moved to source_live_test.go and now asks through the
//     tracker adapter, which is what --fixtures actually drives.
//   - TestPostKeepsTheThreeJiraSearchesApart is retired as a duplicate.
//     pkg/transport/replay_test.go already holds the same check, with the
//     same reasoning in its own comment, next to the code that decides it --
//     and the recorded filenames here were hashes of a body this package no
//     longer builds, so keeping it would have meant pinning the adapter's
//     request shape from the outside.
