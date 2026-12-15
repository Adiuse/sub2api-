-- Large uploads use individually bounded chunks. Finalization transfers ownership
-- of the manifest to the file object; it does not copy or concatenate the payload.
CREATE TABLE local_openai_blobs (
    id TEXT PRIMARY KEY,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('upload','file')),
    object_id TEXT NOT NULL,
    bytes BIGINT NOT NULL CHECK (bytes > 26214400 AND bytes <= 8589934592),
    received BIGINT NOT NULL DEFAULT 0 CHECK (received >= 0 AND received <= bytes),
    UNIQUE (api_key_id,group_id,kind,object_id),
    FOREIGN KEY (api_key_id,group_id,kind,object_id)
        REFERENCES local_openai_objects(api_key_id,group_id,kind,id) ON DELETE CASCADE
);
CREATE TABLE local_openai_blob_parts (
    blob_id TEXT NOT NULL REFERENCES local_openai_blobs(id) ON DELETE CASCADE,
    part_id TEXT NOT NULL,
    bytes BIGINT NOT NULL CHECK (bytes > 0 AND bytes <= 67108864),
    part_order INTEGER,
    PRIMARY KEY(blob_id,part_id),
    UNIQUE(blob_id,part_order)
);
CREATE TABLE local_openai_blob_chunks (
    blob_id TEXT NOT NULL,
    part_id TEXT NOT NULL,
    block_index INTEGER NOT NULL CHECK (block_index >= 0),
    data BYTEA NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 1048576),
    PRIMARY KEY(blob_id,part_id,block_index),
    FOREIGN KEY(blob_id,part_id) REFERENCES local_openai_blob_parts(blob_id,part_id) ON DELETE CASCADE
);
