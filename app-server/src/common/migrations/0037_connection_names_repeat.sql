-- Two connections on one Device may share a name: two Web pages both called
-- Web, say. Nothing tells them apart by name.
DROP INDEX device_connections_name;
