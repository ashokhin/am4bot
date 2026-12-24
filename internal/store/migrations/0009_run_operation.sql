-- "Run now": asks a node's running ambot for a run outside its schedule.
ALTER TABLE node_operations DROP CONSTRAINT node_operations_op_type_check;
ALTER TABLE node_operations ADD CONSTRAINT node_operations_op_type_check
    CHECK (op_type IN ('reconcile', 'delete', 'run'));
