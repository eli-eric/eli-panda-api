#!/bin/sh
# Load a Neo4j dump (e.g. a nightly backup from the PANDA server) into the local
# Neo4j 5 instance used by docker-compose-local.yml, then migrate the store to the
# current format. Works for dumps of Neo4j 4.4 and 5.x databases.
#
#   db/neo4j/restore-dump-local.sh /path/to/2026-12-02-03-00-07-neo4j.dump
#
# Overwrites db/neo4j/dev-instance-v5/data. Run from the repository root.

set -eu

DUMP_FILE="${1:?Usage: $0 <path-to-neo4j.dump>}"
INSTANCE_DIR="${INSTANCE_DIR:-$(pwd)/db/neo4j/dev-instance-v5}"
# Keep in sync with docker-compose-local.yml
NEO4J_IMAGE="neo4j:5.26.33-community@sha256:51d0314ef86074f519003da8dd4daaa9fff72b8479672b742d7cab7f3064e3ed"
CONTAINER_NAME="${CONTAINER_NAME:-panda-dev-neo4j}"

if [ ! -f "${DUMP_FILE}" ]; then
	echo "Dump file not found: ${DUMP_FILE}" >&2
	exit 1
fi

mkdir -p "${INSTANCE_DIR}/data" "${INSTANCE_DIR}/backups"
# neo4j-admin loads <database>.dump from a directory
if [ ! "${DUMP_FILE}" -ef "${INSTANCE_DIR}/backups/neo4j.dump" ]; then
	cp "${DUMP_FILE}" "${INSTANCE_DIR}/backups/neo4j.dump"
fi

echo "Stopping ${CONTAINER_NAME} (if running) ..."
docker stop "${CONTAINER_NAME}" >/dev/null 2>&1 || true

echo "Loading dump ..."
docker run --rm \
	--volume="${INSTANCE_DIR}/data:/data" \
	--volume="${INSTANCE_DIR}/backups:/backups" \
	"${NEO4J_IMAGE}" neo4j-admin database load neo4j --from-path=/backups --overwrite-destination=true

# A 4.4 store must be migrated before Neo4j 5 can open it; BTREE indexes are
# replaced by RANGE indexes. On a store that is already current this is a no-op.
echo "Migrating store to the Neo4j 5 format ..."
docker run --rm \
	--volume="${INSTANCE_DIR}/data:/data" \
	"${NEO4J_IMAGE}" neo4j-admin database migrate neo4j --force-btree-indexes-to-range

echo "Done. Start the stack with: docker compose -f docker-compose-local.yml up -d"
echo "The API applies any pending migrations on start."
