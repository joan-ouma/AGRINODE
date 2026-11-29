# AGRINODE

AGRINODE is a telemetry platform for agricultural IoT. Sensor nodes (ESP8266/ESP32 boards) send temperature, humidity and soil-moisture readings to a server. The server stores them, shows them on a web dashboard, flags unusual readings, and can send commands back to a node, for example to switch on a pump.

Everything runs as Docker containers started by one Docker Compose file.

---

## How it works

```
 ESP node ──MQTT──▶ Ingestion ──▶ Kafka ──┬──▶ Storage ──▶ PostgreSQL (telemetry)
 (or simulator)     (agrinode/     topic:  │                    │
                     telemetry)   raw-     └──▶ Analytics ──▶ MongoDB (history)
                                  telemetry-                    │
                                  stream                        │
                                                 Dashboard ◀── Nginx ◀── API (PostgreSQL)
                                                 (browser)
 Anomaly path:
 PostgreSQL trigger ──▶ anomalies table ──▶ Event Publisher ──▶ Kafka topic: anomaly-events
                                                                     │
 ESP node ◀──MQTT── Command Service ◀────────────────────────────────┘
          agrinode/commands/<nodeId>
```

### Step by step

1. **Sensor data arrives.** A node publishes a JSON reading to the MQTT topic `agrinode/telemetry`, for example `{"temperature":24.1,"humidity":55.0,"soilMoisture":40}`.
2. **Ingestion** (`cmd/ingestion-svc`) receives it from MQTT, rejects readings with impossible humidity, and forwards the raw message to the Kafka topic `raw-telemetry-stream`.
3. **Storage** (`cmd/storage-svc`) reads that topic and inserts each reading into the PostgreSQL `telemetry` table.
4. **Analytics** (`cmd/analytics-svc`) reads the same topic in its own consumer group and stores each reading in MongoDB, with a timestamp. Readings are deleted automatically after 90 days.
5. **Anomaly detection** happens inside PostgreSQL. When a reading is inserted, a trigger compares it with the average of the node's last 10 readings (see [Anomaly rules](#anomaly-rules)). If a rule matches, a row is added to `anomalies`.
6. **Event publishing** (`cmd/event-publisher-svc`) listens for each new `anomalies` row and forwards it to the Kafka topic `anomaly-events`.
7. **Commands** (`cmd/command-svc`) read `anomaly-events`, choose an action for the anomaly type, and publish it over MQTT to `agrinode/commands/<nodeId>`. The node that subscribes to that topic carries out the action.
8. **Dashboard.** The browser loads the React app from Nginx. It asks the API for daily averages (every 10 seconds) and the analytics service for recent history (every 15 seconds).

### Services

| Container | Language | Role |
|---|---|---|
| `agrinode-broker` (Mosquitto) | — | MQTT broker that the nodes connect to. Port 1883 is open to the network. |
| `agrinode-ingestion` | Go | MQTT → Kafka |
| `agrinode-storage` | Go | Kafka → PostgreSQL |
| `agrinode-analytics` | Go | Kafka → MongoDB, and serves `/api/history` |
| `agrinode-event-publisher` | Go | PostgreSQL notifications → Kafka `anomaly-events` |
| `agrinode-command` | Go | Anomalies → MQTT commands to nodes |
| `agrinode-api` (2 replicas) | Go + Gin | Serves `/api/v1/analytics/daily` from PostgreSQL |
| `agrinode-simulator` | Go | Fake ESP node. Publishes random readings every 3 seconds. |
| `agrinode-frontend` | React + Vite, served by nginx | The dashboard |
| `nginx` (compose service) | nginx | The only HTTP entry point. Routes `/` and `/api/*`. |
| `postgres-db` | PostgreSQL 15 | Operational data, aggregates, anomaly rules |
| `agrinode-mongodb` | MongoDB 6 | Reading history |
| `kafka`, `zookeeper` | Confluent Kafka 7.6 | Message queues between services |

### Anomaly rules

These rules live in `db/migrations/002_week6_logic.sql`. Each new reading is compared with the average of the node's last 10 readings.

| Anomaly | Condition | Command sent |
|---|---|---|
| `High Temperature Spike` | temperature > average + 5 °C | `cooling_on` for 300 s |
| `Sudden Humidity Drop` | humidity < average − 10 % | `misters_on` for 120 s |
| `Critically Dry Soil` | soil moisture < average − 100 | `pump_on` for 60 s |

> **Known issue:** `Critically Dry Soil` can never trigger. Soil moisture is limited to 0–100, so a reading can't fall more than 100 points below the average. The pump command is therefore never sent until the rule is changed (see [Known limitations](#known-limitations)).

---

## Getting started

### Requirements
- Docker and Docker Compose
- Port **80** and port **1883** free on the host (or change the MQTT port, see below)

### 1. Create the secrets file

```bash
cp .env.example .env
```

Edit `.env` and replace the `change-me-…` values with strong passwords. Use letters and digits only, because the database password is embedded in a connection URL.

| Variable | Purpose |
|---|---|
| `POSTGRES_USER`, `POSTGRES_PASSWORD` | PostgreSQL login used by all services |
| `MQTT_USER`, `MQTT_PASSWORD` | MQTT login for nodes and backend services |
| `MQTT_HOST_PORT` | Host port for the MQTT broker (default `1883`) |

`.env` is gitignored and must never be committed.

### 2. Create the MQTT password file

The broker refuses anonymous connections. Create the password file with the same user and password as in `.env`:

```bash
docker run --rm -v "$PWD/mosquitto/config:/mosquitto/config" eclipse-mosquitto:2 \
  mosquitto_passwd -b -c /mosquitto/config/passwd agrinode_device "<MQTT_PASSWORD>"
docker run --rm -v "$PWD/mosquitto/config:/c" alpine chmod 644 /c/passwd
```

Run the first command only once. Running it again with `-c` replaces the file.

### 3. Start the stack

```bash
docker compose up -d --build
```

The first build takes several minutes. The Go services compile Kafka client code, which needs a C toolchain.

On first start, PostgreSQL runs the SQL files in `db/migrations/` in order. They create the tables, the daily-average view, the anomaly triggers, and one seed node (`ESP8266-Alpha`, id 1). The files only run when the database volume is empty.

### 4. Check that it works

```bash
# Dashboard page (expect 200)
curl -s -o /dev/null -w "%{http_code}\n" http://localhost/

# Daily averages from PostgreSQL
curl -s http://localhost/api/v1/analytics/daily

# Recent readings from MongoDB (empty list right after the first start)
curl -s http://localhost/api/history

# Watch readings move through the pipeline
docker compose logs -f agrinode-storage agrinode-analytics
```

Then open `http://localhost` in a browser. If you're on a server, use `http://<server-ip>`.

### 5. Connect a real node

1. Give the node the same MQTT user and password as `.env`, the broker's address, and port 1883 (or `MQTT_HOST_PORT`).
2. Use the firmware in `firmware/esp32_node/esp32_node.ino`. Set the WiFi name and password, the server's IP address, and the MQTT credentials. The sketch publishes to `agrinode/telemetry` and listens on `agrinode/commands/1`.
3. Stop the simulator so its fake readings don't mix with real data:
   ```bash
   docker compose stop agrinode-simulator
   ```

---

## Configuration reference

| Setting | Where | Notes |
|---|---|---|
| Secrets | `.env` | Read at startup. A service exits with `required environment variable X is not set` if one is missing. |
| MQTT users | `mosquitto/config/passwd` | Generated in step 2. Gitignored. |
| Broker config | `mosquitto/config/mosquitto.conf` | Anonymous access is off. |
| Reading retention | `retentionDays` in `cmd/analytics-svc/main.go` | 90 days. MongoDB removes expired readings about once a minute. |
| API routes | `cmd/api-svc/main.go`, `cmd/analytics-svc/main.go` | Served under `/api/v1/analytics/daily` and `/api/history`. |
| Gateway routing | `nginx/nginx.conf` | Routes `/`, `/api/history` and `/api/`. |
| Node ID | `firmware/…ino`, `cmd/storage-svc/main.go` | Telemetry is always stored under node 1, and the firmware listens on `agrinode/commands/1`. |

## Day-to-day commands

```bash
docker compose ps                         # what is running
docker compose logs -f agrinode-command   # watch anomaly detection and commands
docker compose restart agrinode-api       # restart one service
docker compose down                       # stop everything (data is kept)
docker compose down -v                    # stop and DELETE all data
```

To open a PostgreSQL shell (the database port is not published to the host):

```bash
docker exec -it agrinode-postgres psql -U agrinode_admin -d agrinode
```

---

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `required environment variable POSTGRES_DSN is not set`, or a `set POSTGRES_PASSWORD in .env` error | `.env` is missing or incomplete. Complete step 1. |
| `failed to bind host port 0.0.0.0:1883` | Another program uses port 1883. Set `MQTT_HOST_PORT=1885` (or another free port) in `.env` and run `docker compose up -d`. |
| Node can't connect to the broker | Check the MQTT user and password, that port 1883 is reachable from the node's network, and that the password file exists (step 2). |
| Dashboard shows "No data available" in the history table | Nothing has been stored in MongoDB yet. Wait for readings to arrive or check `docker compose logs agrinode-analytics`. |
| Dashboard charts are empty | Storage hasn't written any rows yet. Check `docker compose logs agrinode-storage`. |
| Frontend or API returns 502 after a restart | Run `docker compose restart nginx` so it picks up the new API container addresses. |

---

## Known limitations

These are open items to address before the platform is trusted in production.

- **Dry-soil alarm never fires.** See the [anomaly rules](#anomaly-rules). The rule compares a reading with the average minus 100, which can't happen with a 0–100 sensor. A sensible threshold is needed, for example "below 20 %".
- **Single node assumed.** Storage always writes readings as node 1, and the command service addresses commands by the node ID in the anomaly. Multiple nodes need the node ID to come from the message.
- **No HTTPS and no login.** The dashboard and API are open to anyone who can reach port 80. Put a TLS proxy in front and add authentication before exposing it publicly.
- **The firmware has its MQTT password written in.** `firmware/esp32_node/esp32_node.ino` contains the old password `farm_secret`. Change it to match your `.env`, and keep the edited sketch out of git.
- **History has no export.** The dashboard shows the latest 20 readings. Readings older than 90 days are deleted.
- **Kafka and Zookeeper are single-instance** with no replication. Good enough for one farm; not for high availability.

---

## Project layout

```
cmd/                      One folder per Go service (main.go each)
internal/config/          Reads required settings from environment variables
internal/core/            Domain rules and interfaces (telemetry validation)
db/migrations/            PostgreSQL schema, views, triggers (run in order)
mosquitto/config/         MQTT broker configuration (password file is generated)
nginx/nginx.conf          Gateway routing
frontend/                 React dashboard (Vite). frontend/nginx.conf serves the build.
firmware/esp32_node/      Arduino sketch for the ESP32 sensor node
Dockerfile.<service>      One image per Go service
docker-compose.yml        Defines the whole stack
.env.example              Template for the secrets file
```

---

## Tech stack

- **Backend:** Go, Gin, confluent-kafka-go, paho MQTT, lib/pq, MongoDB driver
- **Frontend:** React, Vite, Recharts, Lucide React
- **Data:** PostgreSQL 15, MongoDB 6, Apache Kafka 7.6, Eclipse Mosquitto 2
- **Infrastructure:** Docker, Docker Compose, nginx
