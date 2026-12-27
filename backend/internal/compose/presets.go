package compose

// Preset is a ready compose text for a popular service. Name is the service name it
// suggests (and the host name the step reaches it by). The image tags are proven by
// the real-Docker test of the worker (internal/node/runner).
type Preset struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Name    string `json:"name"`
	Compose string `json:"compose"`
}

// Presets lists the presets in the order the dashboard shows them.
func Presets() []Preset {
	return []Preset{
		{ID: "postgres", Title: "Postgres", Name: "postgres", Compose: postgresCompose},
		{ID: "mysql", Title: "MySQL", Name: "mysql", Compose: mysqlCompose},
		{ID: "redis", Title: "Redis", Name: "redis", Compose: redisCompose},
	}
}

// Postgres 17 keeps its data in /var/lib/postgresql/data (18 uses another folder).
// pg_isready is asked on 127.0.0.1: while the image sets itself up, it runs a temporary
// server that listens on a socket only, and a check without -h would pass too early.
const postgresCompose = `services:
  postgres:
    image: postgres:17
    environment:
      POSTGRES_PASSWORD: ${FARM_PASSWORD}
      POSTGRES_DB: app
    tmpfs:
      - /var/lib/postgresql/data
    healthcheck:
      test: ["CMD", "pg_isready", "-h", "127.0.0.1", "-U", "postgres"]
      interval: 2s
      timeout: 3s
      retries: 30
    x-farm-env:
      DATABASE_URL: postgres://postgres:${FARM_PASSWORD}@postgres:5432/app?sslmode=disable
`

// The options keep MySQL small enough for 1 GB in memory.
const mysqlCompose = `services:
  mysql:
    image: mysql:8.4
    mem_limit: 1g
    command: --skip-log-bin --innodb-use-native-aio=0 --innodb-redo-log-capacity=32M --performance-schema=OFF
    environment:
      MYSQL_ROOT_PASSWORD: ${FARM_PASSWORD}
      MYSQL_DATABASE: app
      MYSQL_USER: app
      MYSQL_PASSWORD: ${FARM_PASSWORD}
    tmpfs:
      - /var/lib/mysql
    healthcheck:
      test: ["CMD", "mysqladmin", "ping", "-h", "127.0.0.1"]
      interval: 3s
      timeout: 3s
      retries: 40
    x-farm-env:
      MYSQL_URL: mysql://app:${FARM_PASSWORD}@mysql:3306/app
`

// Redis has no password: the network of the step is private to it.
const redisCompose = `services:
  redis:
    image: redis:8
    command: --save "" --appendonly no
    tmpfs:
      - /data
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 2s
      timeout: 3s
      retries: 30
    x-farm-env:
      REDIS_URL: redis://redis:6379/0
`
