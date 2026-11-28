# Historical repository fixture

The public v1.1.0 tag (98011183ecbd3da93eb6bc38191507eb71c3ca81)
produced these objects. This synthetic directory backup contains one file,
`example.txt`, with the bytes `Hoba Light historical compatibility fixture\n`.

To regenerate, build the combined command from that revision using the
version and commit shown above. Back up a directory with the synthetic file
and copy `store.yaml` and `objects/` unchanged into `repository/`. Agent
caches and logs are unnecessary. The test discovers the session ID from
the fixture, since timestamps change the IDs on regeneration.
