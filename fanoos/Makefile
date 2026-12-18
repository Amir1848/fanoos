DB_URL=postgres://postgres:postgres@localhost:5432/fanoos?sslmode=disable
ROOT_DB_URL=postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable
MIGRATION_DIR=scripts/migrations

db:
	psql "$(ROOT_DB_URL)" -tc "SELECT 1 FROM pg_database WHERE datname = 'fanoos'" | grep -q 1 || psql "$(ROOT_DB_URL)" -c "CREATE DATABASE fanoos"

.PHONY: db drop-db reset-db migrate-up
drop-db:
	psql "$(ROOT_DB_URL)" -X -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS fanoos"

reset-db:
	$(MAKE) drop-db
	$(MAKE) db
	$(MAKE) migrate-up

new:
	migrate create -ext sql -dir $(MIGRATION_DIR) -seq $(name)

migrate-up:
	migrate -database "$(DB_URL)" -path $(MIGRATION_DIR) up

migrate-down:
	migrate -database "$(DB_URL)" -path $(MIGRATION_DIR) down 1

migrate-reset:
	migrate -database "$(DB_URL)" -path $(MIGRATION_DIR) down

migrate-force:
	migrate -database "$(DB_URL)" -path $(MIGRATION_DIR) force $(version)

migrate-status:
	migrate -database "$(DB_URL)" -path $(MIGRATION_DIR) version

help:
	@echo "Makefile commands:"
	@echo "  make db                           # Create the fanoos database (if missing)"
	@echo "  make drop-db                       # Delete the fanoos database and all its data"
	@echo "  make reset-db                      # Delete and recreate fanoos, then apply all migrations"
	@echo "  make new name=create_users_table   # Create a new migration"
	@echo "  make migrate-up                    # Apply all migrations"
	@echo "  make migrate-down                  # Rollback last migration"
	@echo "  make migrate-reset                 # Rollback all migrations"
	@echo "  make migrate-force version=1       # Force migration version"
	@echo "  make migrate-status                # Check migration status"