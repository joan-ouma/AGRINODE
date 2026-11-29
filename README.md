# AGRINODE

AGRINODE is a full-stack, event-driven telemetry platform designed for agricultural IoT. It features a complete closed-loop automation architecture capable of ingesting real-time sensor data, detecting environmental anomalies, and autonomously issuing mitigation commands to edge devices.

##  Architecture

The system is built using a modern microservices architecture, entirely orchestrated via Docker Compose:

###  Data Ingestion & Storage
- **Simulator**: Emulates an ESP8266 microcontroller publishing temperature, humidity, and soil moisture data.
- **MQTT Broker (Mosquitto)**: Handles lightweight M2M communication with edge nodes.
- **Ingestion Service (Go)**: Subscribes to MQTT topics and securely forwards high-volume raw telemetry to Kafka.
- **Kafka / Zookeeper**: The central nervous system, handling high-throughput asynchronous message brokering.
- **Storage Service (Go)**: Consumes the raw data stream from Kafka and persists it to the database.

###  Analytics & Automation
- **PostgreSQL**: The primary operational database. It utilizes SQL triggers and views to compute real-time daily averages and detect critical anomalies (e.g., sudden temperature spikes or soil moisture drops).
- **Event Publisher Service (Go)**: Listens to PostgreSQL database triggers (`anomaly_channel`) and broadcasts detected anomalies back into a Kafka topic.
- **Command Service (Go)**: The autonomous decision engine. It consumes anomaly events from Kafka and fires specific mitigation commands (like `cooling_on` or `pump_on`) back to the specific edge node via MQTT.
- **MongoDB & Analytics Service**: Stores and serves long-term historical data logs for the dashboard.

###  Frontend Dashboard
- **React + Vite**: A modern, glassmorphic UI that provides a mobile-responsive dashboard.
- **Nginx API Gateway**: Routes frontend requests seamlessly to the appropriate backend Go APIs.
- Features real-time charting (Recharts), live device tracking, and historical data logs.

## Getting Started

Ensure you have Docker and Docker Compose installed on your system.

### 1. Configure Secrets
Secrets are read from a `.env` file (never committed to git):
```bash
cp .env.example .env
# edit .env: set POSTGRES_PASSWORD and MQTT_PASSWORD to strong values
```

Create the MQTT password file used by the broker (the user must match `MQTT_USER` in `.env`):
```bash
docker run --rm -v "$PWD/mosquitto/config:/mosquitto/config" eclipse-mosquitto:2 \
  mosquitto_passwd -b -c /mosquitto/config/passwd agrinode_device "<MQTT_PASSWORD>"
docker run --rm -v "$PWD/mosquitto/config:/c" alpine chmod 644 /c/passwd
```
The ESP32 firmware (`firmware/esp32_node/esp32_node.ino`) must use the same MQTT user and password.

### 2. Build and Run the Stack
```bash
docker compose up -d --build
```
This starts the databases, message brokers, microservices, and the production frontend behind Nginx.
The database schema in `db/migrations/` is applied automatically the first time Postgres starts.
Only port **80** (HTTP) and the MQTT port (**1883**, or `MQTT_HOST_PORT` from `.env`) are published to the host.

### 3. Access the Dashboard
Navigate to `http://localhost` (or `http://<server-ip>` when hosted). The dashboard is fully mobile-responsive and will display live incoming telemetry data immediately.

### 4. Monitor the Autonomous Loop
You can watch the system detect anomalies and issue commands by checking the command service logs:
```bash
docker compose logs -f agrinode-command
```

## Tech Stack
- **Backend**: Go (Golang)
- **Frontend**: React.js, Vite, Lucide React, Recharts
- **Databases**: PostgreSQL, MongoDB
- **Brokers**: Apache Kafka, Eclipse Mosquitto (MQTT)
- **Infrastructure**: Docker, Docker Compose, Nginx
