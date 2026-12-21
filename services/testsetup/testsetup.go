package testsetup

import (
	"context"
	"log"
	"panda/apigateway/config"
	"panda/apigateway/db"
	"path/filepath"

	"github.com/joho/godotenv"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

// Shared test driver and session
var TestDriver neo4j.DriverWithContext
var TestSession neo4j.SessionWithContext
var Config config.Config

func init() {
	InitTestDatabase()
}

// InitTestDatabase initializes the shared test Neo4j connection
func InitTestDatabase() {
	ctx := context.Background()
	if TestDriver != nil {
		return
	}
	projectRoot, _ := filepath.Abs("../../") // Adjust based on your structure
	err := godotenv.Load(filepath.Join(projectRoot, ".env"))
	if err != nil {
		log.Println("Warning: No .env file found, using system environment variables")
	}

	// Load environment variables from a .env file (if any)
	Config, err := config.LoadConfiguraion()
	if err != nil {
		log.Fatal("Failed to load configuration:", err)
	}

	// Initialize Neo4j driver
	td := db.CreateNeo4jMainInstanceOrPanics(Config.Neo4jUsername, Config.Neo4jPassword, Config.Neo4jHost, Config.Neo4jPort, Config.Neo4jSchema)
	TestDriver = *td
	TestSession = TestDriver.NewSession(ctx, neo4j.SessionConfig{})
}

// CleanTestDatabase removes all test data after each test
func CleanTestDatabase() {
	// _, err := TestSession.Run("MATCH (n) DETACH DELETE n", nil)
	// if err != nil {
	// 	log.Println("Error cleaning up database:", err)
	// }
}

// CloseTestDatabase closes the Neo4j driver after tests
func CloseTestDatabase() {
	ctx := context.Background()
	TestSession.Close(ctx)
	TestDriver.Close(ctx)
}

// Exec runs a write query on the shared test session and consumes the result, so
// the auto-commit transaction is committed before the test goes on. With driver
// v5 an unconsumed result can leave the write invisible to other sessions (the
// services under test open their own), which makes tests order-dependent.
func Exec(ctx context.Context, query string, params map[string]any) error {
	res, err := TestSession.Run(ctx, query, params)
	if err != nil {
		return err
	}
	_, err = res.Consume(ctx)
	return err
}
