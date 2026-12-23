-- How many times an orchestrator process has claimed this operation.
-- ClaimPendingOperations increments it, ReleaseOperations gives back the
-- claim of an operation a graceful shutdown interrupted, and
-- RequeueStaleOperations fails an orphaned operation outright once it
-- reaches the limit instead of requeueing it again: an operation that
-- crashes its orchestrator every time it runs must not keep doing so
-- forever.
ALTER TABLE node_operations ADD COLUMN attempts INT NOT NULL DEFAULT 0;
