// Command db-roles provisions separate database logins for the two services.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
	log.Print("database service roles are ready")
}

func run() error {
	dsn := os.Getenv("ADMIN_DATABASE_URL")
	catalogPassword := os.Getenv("CATALOG_DB_PASSWORD")
	submissionsPassword := os.Getenv("SUBMISSIONS_DB_PASSWORD")
	if dsn == "" || len(catalogPassword) < 12 || len(submissionsPassword) < 12 || catalogPassword == submissionsPassword {
		return errors.New("set ADMIN_DATABASE_URL and distinct CATALOG_DB_PASSWORD and SUBMISSIONS_DB_PASSWORD of at least 12 bytes")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin role setup: %w", err)
	}
	defer tx.Rollback(ctx)
	for _, role := range []struct{ name, password string }{
		{"grading_catalog", catalogPassword},
		{"grading_submissions", submissionsPassword},
	} {
		if err := ensureRole(ctx, tx, role.name, role.password); err != nil {
			return err
		}
	}
	var databaseName string
	if err := tx.QueryRow(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil {
		return fmt.Errorf("read database name: %w", err)
	}
	var grantConnect string
	if err := tx.QueryRow(ctx, `SELECT format('GRANT CONNECT ON DATABASE %I TO grading_catalog, grading_submissions', $1)`, databaseName).Scan(&grantConnect); err != nil {
		return fmt.Errorf("format database grant: %w", err)
	}
	statements := []string{
		grantConnect,
		`GRANT USAGE ON SCHEMA catalog TO grading_catalog`,
		`GRANT SELECT ON ALL TABLES IN SCHEMA catalog TO grading_catalog`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA catalog GRANT SELECT ON TABLES TO grading_catalog`,
		`GRANT USAGE ON SCHEMA submissions TO grading_submissions`,
		`GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA submissions TO grading_submissions`,
		`GRANT DELETE ON TABLE submissions.sessions TO grading_submissions`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA submissions GRANT SELECT, INSERT, UPDATE ON TABLES TO grading_submissions`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement); err != nil {
			return fmt.Errorf("grant service permissions: %w", err)
		}
	}
	var catalogRead, catalogWrite, catalogOtherSchema bool
	var submissionsRead, submissionsWrite, sessionsDelete, submissionsOtherSchema bool
	if err := tx.QueryRow(ctx, `SELECT
		has_table_privilege('grading_catalog', 'catalog.task_versions', 'SELECT'),
		has_table_privilege('grading_catalog', 'catalog.task_versions', 'INSERT'),
		has_schema_privilege('grading_catalog', 'submissions', 'USAGE'),
		has_table_privilege('grading_submissions', 'submissions.submissions', 'SELECT'),
		has_table_privilege('grading_submissions', 'submissions.submissions', 'INSERT'),
		has_table_privilege('grading_submissions', 'submissions.sessions', 'DELETE'),
		has_schema_privilege('grading_submissions', 'catalog', 'USAGE')`).Scan(
		&catalogRead, &catalogWrite, &catalogOtherSchema,
		&submissionsRead, &submissionsWrite, &sessionsDelete, &submissionsOtherSchema); err != nil {
		return fmt.Errorf("verify service permissions: %w", err)
	}
	if !catalogRead || catalogWrite || catalogOtherSchema || !submissionsRead || !submissionsWrite || !sessionsDelete || submissionsOtherSchema {
		return errors.New("service roles have unexpected database permissions")
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit role setup: %w", err)
	}
	return nil
}

func ensureRole(ctx context.Context, tx pgx.Tx, name, password string) error {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, name).Scan(&exists); err != nil {
		return fmt.Errorf("check role %s: %w", name, err)
	}
	var quotedPassword string
	if err := tx.QueryRow(ctx, `SELECT quote_literal($1)`, password).Scan(&quotedPassword); err != nil {
		return fmt.Errorf("quote role password: %w", err)
	}
	command := "CREATE ROLE " + name + " LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD " + quotedPassword
	if exists {
		command = "ALTER ROLE " + name + " LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD " + quotedPassword
	}
	if _, err := tx.Exec(ctx, command); err != nil {
		return fmt.Errorf("configure role %s: %w", name, err)
	}
	return nil
}
