package db

import (
	"errors"

	"panda/apigateway/db/neo4jmigrate"

	"github.com/rs/zerolog/log"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// MigrateNeo4jMainInstance applies the pending migrations from db/neo4j/migrations.
// It uses its own driver (closed afterwards) so the application driver is unaffected.
// TLS follows the configured schema, e.g. bolt+s://.
func MigrateNeo4jMainInstance(userName string, password string, host string, port string, schema string) {
	driver, err := neo4j.NewDriverWithContext(schema+host+":"+port, neo4j.BasicAuth(userName, password, ""))
	if err != nil {
		log.Fatal().Msg(err.Error())
	}

	dbDriver, err := neo4jmigrate.WithInstance(driver, neo4jmigrate.Config{MultiStatement: true})
	if err != nil {
		log.Fatal().Msg(err.Error())
	}

	m, err := migrate.NewWithDatabaseInstance("file://db/neo4j/migrations", "neo4j", dbDriver)
	// if there is a db error log and shut down
	if err != nil {
		log.Fatal().Msg(err.Error())
	}
	defer m.Close()

	log.Info().Msg("Applay migrations...")
	// if there is an error in migrations log and shut down, if its successful or there are no changes we can continue
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		log.Fatal().Msg(err.Error())
	}
	log.Info().Msg("Migrations OK")
}
