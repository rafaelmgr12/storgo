-- Node whose receipts a source holds. Empty on a destination, and on a source
-- from before this column existed.
ALTER TABLE binding ADD COLUMN receipts_from TEXT NOT NULL DEFAULT ''
 CHECK(length(receipts_from) IN (0,64) AND receipts_from NOT GLOB '*[^0-9a-f]*');
