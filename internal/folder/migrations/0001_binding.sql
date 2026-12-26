CREATE TABLE binding (
 one INTEGER PRIMARY KEY CHECK(one=1),
 role TEXT NOT NULL CHECK(role IN ('source','dest')),
 root_id TEXT NOT NULL CHECK(length(root_id)=64 AND root_id NOT GLOB '*[^0-9a-f]*'),
 -- Empty on a destination until it reads the first page from its source.
 folder_id TEXT NOT NULL CHECK(folder_id NOT GLOB '*[^0-9a-f]*'
   AND (length(folder_id)=64 OR (folder_id='' AND role='dest'))),
 seen_folder_id TEXT NOT NULL DEFAULT '' CHECK(seen_folder_id NOT GLOB '*[^0-9a-f]*'
   AND length(seen_folder_id) IN (0,64))
);
