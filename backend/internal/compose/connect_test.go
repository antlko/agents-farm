package compose

import "testing"

// The dashboard writes x-farm-env into the text of a service (web-ui/src/lib/composeFarmEnv.ts and
// serviceConnect.ts). These are the lines it writes, for each kind, in block and list form, with a comment and a
// quoted value. The real parser must accept them.
func TestDashboardGeneratedFarmEnvParses(t *testing.T) {
	text := `services:
  # the api
  api:
    image: my/app:1 # pinned
    environment:
      PORT: "8080"
    x-farm-env:
      API_HOST: api
      API_PORT: 8080
      API_URL: http://api:8080
      API_TOKEN: ${API_TOKEN}
      API_REGION: "eu west"
  db:
    image: postgres:17
    x-farm-env:
      - DB_HOST=db
      - DB_URL=postgres://postgres:${FARM_PASSWORD}@db:5432/app?sslmode=disable
      - DB_PASSWORD=${FARM_PASSWORD}
  cache:
    image: redis:8
    x-farm-env:
      CACHE_URL: redis://cache:6379/0
  mongo:
    image: mongo:7
    x-farm-env:
      MONGO_URL: mongodb://u:${MONGO_PASSWORD}@mongo:27017/d
  mq:
    image: rabbitmq:4
    x-farm-env:
      MQ_URL: amqp://guest:${FARM_PASSWORD}@mq:5672/
  my:
    image: mysql:8.4
    x-farm-env:
      MY_URL: mysql://root:${MY_PW}@my:3306/d
`
	svcs := parseOK(t, text)
	if len(svcs) != 6 {
		t.Fatalf("services: %d", len(svcs))
	}
	if got := svcs[0].FarmEnv["API_URL"]; got != "http://api:8080" {
		t.Errorf("API_URL = %q", got)
	}
	if got := svcs[0].FarmEnv["API_REGION"]; got != "eu west" {
		t.Errorf("API_REGION = %q", got)
	}
	if got := svcs[1].FarmEnv["DB_URL"]; got != "postgres://postgres:${FARM_PASSWORD}@db:5432/app?sslmode=disable" {
		t.Errorf("DB_URL = %q", got)
	}
	if got := svcs[0].FarmEnv["API_PORT"]; got != "8080" {
		t.Errorf("API_PORT = %q", got)
	}
}
