#!/bin/sh
set -e

# The server runs the database migrations itself on startup (see runDBMigration in main.go),
# so there is nothing to do here but start it.
echo "Starting the server..."
exec "$@"
