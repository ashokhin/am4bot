-- The version the node's ambot named when it last fetched its config; NULL
-- if it never has, or is too old to say.
ALTER TABLE nodes ADD COLUMN ambot_version TEXT;
