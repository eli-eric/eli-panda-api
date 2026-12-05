package config

// tag::import[]
import (
	"os"
	"strconv"

	_ "github.com/joho/godotenv/autoload"
)

/**
 * ReadConfig reads the application settings from enviroment varibales - its possible to use .env file
 */

func LoadConfiguraion() (*Config, error) {
	config := Config{}

	config.JwtSecret = os.Getenv("API_JWT_SECRET")
	config.Port = os.Getenv("API_PORT")
	config.SaltRounds = parseIntWithDefaultValue(os.Getenv("BCRYPT_SALT_ROUNDS"), 12)
	config.Neo4jHost = os.Getenv("NEO4J_HOST")
	config.Neo4jPort = os.Getenv("NEO4J_PORT")
	config.Neo4jUsername = os.Getenv("NEO4J_USER")
	config.Neo4jPassword = os.Getenv("NEO4J_PASSWORD")
	config.Neo4jSchema = os.Getenv("NEO4J_SCHEMA")

	config.ApiIntegrationBeamlinesOKBaseUrl = os.Getenv("API_INTEGRATION_B_OKBASE_GET_EMPLOYEES_URL")
	config.ApiIntegrationBeamlinesOKBaseApiKey = os.Getenv("API_INTEGRATION_B_OKBASE_API_KEY")

	config.ApiIntegrationBeamlinesWOSBaseUrl = os.Getenv("API_INTEGRATION_B_WOS_STARTER_API_URL")
	config.ApiIntegrationBeamlinesWOSBaseApiKey = os.Getenv("API_INTEGRATION_B_WOS_STARTER_API_KEY")

	config.AuthUserStatusCacheTTLSeconds = parseIntWithDefaultValue(os.Getenv("AUTH_USER_STATUS_CACHE_TTL_SECONDS"), 60)

	config.McpServiceSecret = os.Getenv("API_MCP_SERVICE_SECRET")

	return &config, nil
}

func parseIntWithDefaultValue(inputString string, defaultValue int32) int {
	result, err := strconv.ParseInt(inputString, 10, 32)

	if err != nil {
		result = int64(defaultValue)
	}

	return int(result)
}

type Config struct {
	Neo4jHost     string
	Neo4jPort     string
	Neo4jUsername string
	Neo4jPassword string
	Neo4jSchema   string

	Port                          string
	JwtSecret                     string
	SaltRounds                    int
	AuthUserStatusCacheTTLSeconds int

	// McpServiceSecret authenticates panda-mcp at the MCP token endpoint
	// (POST /v1/auth/mcp/token). Empty means the endpoint is not registered.
	McpServiceSecret string

	// API integrations
	// Beamlines OKBase
	ApiIntegrationBeamlinesOKBaseUrl    string
	ApiIntegrationBeamlinesOKBaseApiKey string

	// Beamlines WOS
	ApiIntegrationBeamlinesWOSBaseUrl    string
	ApiIntegrationBeamlinesWOSBaseApiKey string
}
