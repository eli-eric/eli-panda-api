// Package neo4jmigrate is a golang-migrate database driver for Neo4j built on
// neo4j-go-driver v5.
//
// It replaces github.com/golang-migrate/migrate/v4/database/neo4j, which is
// pinned to a 2020 pre-release of the Go driver and creates its version
// constraint with Neo4j 4 syntax (CREATE CONSTRAINT ON ... ASSERT ...) that
// Neo4j 5 rejects, so a fresh Neo4j 5 database could not be migrated.
//
// The data model is unchanged: one SchemaMigration node per applied version
// with version, dirty and ts properties. Databases migrated by the upstream
// driver keep working without any change.
package neo4jmigrate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/multistmt"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// MigrationsLabel is the label of the version nodes (same as upstream).
const MigrationsLabel = "SchemaMigration"

// DefaultMultiStatementMaxSize limits the size of a single statement (same as upstream).
const DefaultMultiStatementMaxSize = 10 * 1 << 20 // 10 MB

var statementSeparator = []byte(";")

// Config controls how migration files are executed.
type Config struct {
	// MultiStatement splits each migration file on ";" and runs all statements in
	// one write transaction.
	MultiStatement        bool
	MultiStatementMaxSize int
}

// Neo4j implements database.Driver. Create it with WithInstance.
type Neo4j struct {
	driver neo4j.DriverWithContext
	config Config
	lock   uint32
}

// WithInstance wraps an open driver. The migrate instance owns the driver
// afterwards: closing it (migrate.Close) closes the driver.
func WithInstance(driver neo4j.DriverWithContext, config Config) (database.Driver, error) {
	if config.MultiStatementMaxSize <= 0 {
		config.MultiStatementMaxSize = DefaultMultiStatementMaxSize
	}
	n := &Neo4j{driver: driver, config: config}
	if err := n.ensureVersionConstraint(context.Background()); err != nil {
		return nil, err
	}
	return n, nil
}

// Open is required by database.Driver. This driver is only used through
// WithInstance, so URL-based opening is not supported.
func (n *Neo4j) Open(string) (database.Driver, error) {
	return nil, errors.New("neo4jmigrate: use WithInstance")
}

func (n *Neo4j) Close() error {
	return n.driver.Close(context.Background())
}

// Lock is process-local, like upstream: Neo4j has no advisory locks.
func (n *Neo4j) Lock() error {
	if !atomic.CompareAndSwapUint32(&n.lock, 0, 1) {
		return database.ErrLocked
	}
	return nil
}

func (n *Neo4j) Unlock() error {
	if !atomic.CompareAndSwapUint32(&n.lock, 1, 0) {
		return database.ErrNotLocked
	}
	return nil
}

func (n *Neo4j) Run(migration io.Reader) error {
	ctx := context.Background()
	statements, err := n.statements(migration)
	if err != nil {
		return err
	}
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	if !n.config.MultiStatement {
		result, err := session.Run(ctx, statements[0], nil)
		if err != nil {
			return err
		}
		_, err = result.Consume(ctx)
		return err
	}

	// Statements are read before the transaction starts, so a retried
	// transaction runs them again instead of reading an exhausted reader.
	_, err = session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (any, error) {
		for _, stmt := range statements {
			result, err := tx.Run(ctx, stmt, nil)
			if err != nil {
				return nil, err
			}
			if _, err := result.Consume(ctx); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}

// statements returns the migration as a list of statements: the whole body when
// multi-statement mode is off, otherwise the non-empty ";"-separated parts.
func (n *Neo4j) statements(migration io.Reader) ([]string, error) {
	if !n.config.MultiStatement {
		body, err := io.ReadAll(migration)
		if err != nil {
			return nil, err
		}
		return []string{string(body)}, nil
	}
	var statements []string
	err := multistmt.Parse(migration, statementSeparator, n.config.MultiStatementMaxSize, func(stmt []byte) bool {
		trimmed := bytes.TrimSuffix(bytes.TrimSpace(stmt), statementSeparator)
		if len(bytes.TrimSpace(trimmed)) > 0 {
			statements = append(statements, string(trimmed))
		}
		return true
	})
	return statements, err
}

func (n *Neo4j) SetVersion(version int, dirty bool) error {
	ctx := context.Background()
	query := fmt.Sprintf("MERGE (sm:%s {version: $version}) SET sm.dirty = $dirty, sm.ts = datetime()", MigrationsLabel)
	_, err := neo4j.ExecuteQuery(ctx, n.driver, query,
		map[string]any{"version": version, "dirty": dirty},
		neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithWritersRouting())
	return err
}

func (n *Neo4j) Version() (int, bool, error) {
	ctx := context.Background()
	query := fmt.Sprintf(`MATCH (sm:%s) RETURN sm.version AS version, sm.dirty AS dirty
ORDER BY COALESCE(sm.ts, datetime({year: 0})) DESC, sm.version DESC LIMIT 1`, MigrationsLabel)
	res, err := neo4j.ExecuteQuery(ctx, n.driver, query, nil,
		neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithReadersRouting())
	if err != nil {
		return database.NilVersion, false, err
	}
	if len(res.Records) == 0 {
		return database.NilVersion, false, nil
	}
	record := res.Records[0]
	version, ok := record.Get("version")
	versionInt, isInt := version.(int64)
	if !ok || !isInt {
		return database.NilVersion, false, nil
	}
	dirty, _ := record.Get("dirty")
	dirtyBool, _ := dirty.(bool)
	return int(versionInt), dirtyBool, nil
}

// Drop deletes the whole graph, as upstream does.
func (n *Neo4j) Drop() error {
	_, err := neo4j.ExecuteQuery(context.Background(), n.driver, "MATCH (n) DETACH DELETE n", nil,
		neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithWritersRouting())
	return err
}

// ensureVersionConstraint creates the uniqueness constraint on the version
// property. The syntax works on Neo4j 4.4 and 5, and IF NOT EXISTS makes it a
// no-op where upstream already created an (unnamed) equivalent constraint.
func (n *Neo4j) ensureVersionConstraint(ctx context.Context) error {
	query := fmt.Sprintf("CREATE CONSTRAINT IF NOT EXISTS FOR (sm:%s) REQUIRE sm.version IS UNIQUE", MigrationsLabel)
	_, err := neo4j.ExecuteQuery(ctx, n.driver, query, nil,
		neo4j.EagerResultTransformer, neo4j.ExecuteQueryWithWritersRouting())
	return err
}
