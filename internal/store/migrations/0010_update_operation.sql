-- "Update all nodes": one operation per node, each queued by the one before
-- it once that node came up healthy, so a broken image stops at the first.
ALTER TABLE node_operations DROP CONSTRAINT node_operations_op_type_check;
ALTER TABLE node_operations ADD CONSTRAINT node_operations_op_type_check
    CHECK (op_type IN ('reconcile', 'delete', 'run', 'update'));
