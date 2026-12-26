# DeployCP v1.2 schema history

A fresh database applies versions 1 through 5 in `deploycp_schema`. The installer refuses an existing installation. The application refuses a nonempty database without a v1.2 ledger, an empty or discontinuous ledger, and versions newer than the binary supports.

The first step creates the shared `platforms` table, runtime variables, platform permissions, sessions, authentication factors and settings. Website owns the platform schema. GoApp reads and updates the same records. The initial database-tool policy requires an administrator and leaves automatic sign-in off.

Version 2 adds the operation journal. It contains only actor IDs, operation kinds, stages, states and timestamps. Terminal jobs expire after 30 days.

Version 3 adds the backup data authentication field. Existing archives do not gain a signature during migration.

Version 4 adds `platforms.public_subpath`. The empty default keeps the existing document root. A selected subfolder changes the public Nginx root without moving the platform directory or changing the backup source.

Append each future change to `schemaMigrations` in `internal/bootstrap/database.go`. The migration and its ledger entry commit together. Test failure, rollback and repeated startup. Restore a matching binary, configuration and SQLite snapshot together when reverting a release.

SQLite uses WAL, a five-second busy timeout, foreign keys and bounded connection pools. Hourly maintenance requests a passive checkpoint and prunes expired sessions, activity older than 30 days and audit history older than 90 days in batches of up to 5,000 rows per category. Retain independent backups if you need a longer history.

Application environment values in SQLite use the panel secret and are bound to their platform and variable name. Keep the root configuration and database backup private. The service manager still needs access to the runtime environment on the host.
