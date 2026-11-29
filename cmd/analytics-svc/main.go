package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/confluentinc/confluent-kafka-go/kafka"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// SensorData is the shape of a reading in MongoDB and in the /api/history response.
// The bson tags keep the stored field names identical to the JSON names the dashboard reads.
type SensorData struct {
	Temperature  float32   `json:"temperature" bson:"temperature"`
	Humidity     float32   `json:"humidity" bson:"humidity"`
	SoilMoisture int       `json:"soilMoisture" bson:"soilMoisture"`
	Timestamp    time.Time `json:"timestamp" bson:"timestamp"`
}

// rawReading is the payload the ingestion service pushes to Kafka (no timestamp).
type rawReading struct {
	Temperature  float32 `json:"temperature"`
	Humidity     float32 `json:"humidity"`
	SoilMoisture int     `json:"soilMoisture"`
}

// retentionDays is how long sensor readings are kept before MongoDB deletes them.
const retentionDays = 90

var collection *mongo.Collection

func main() {
	// 1. Connect to MongoDB
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	mongoClient, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://agrinode-mongodb:27017"))
	if err != nil {
		log.Fatal("failed to connect to mongo: ", err)
	}
	defer mongoClient.Disconnect(context.Background())

	collection = mongoClient.Database("agrinode").Collection("telemetry")
	fmt.Println("Analytics service connected to MongoDB.")

	// Readings expire 90 days after their timestamp (MongoDB TTL index).
	// The index also keeps the history query fast. A plain timestamp index created by an
	// earlier version would conflict with it, so that one is dropped first (ignoring "not found").
	_, _ = collection.Indexes().DropOne(ctx, "timestamp_-1")
	if _, err := collection.Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "timestamp", Value: -1}},
		Options: options.Index().SetName("timestamp_ttl_90d").SetExpireAfterSeconds(int32(retentionDays * 24 * 3600)),
	}); err != nil {
		log.Fatal("failed to create timestamp TTL index: ", err)
	}

	// 2. Start the Kafka consumer that writes every reading to MongoDB.
	// It has its own consumer group, so it receives the same stream as storage-svc independently.
	go consumeTelemetry()

	// 3. Set up the HTTP Routes
	http.HandleFunc("/api/history", getTelemetryHistory)

	// 4. Start the Server
	port := ":8080"
	fmt.Printf("API Server is running and listening on http://localhost%s\n", port)
	if err := http.ListenAndServe(port, nil); err != nil {
		log.Fatal("Server crashed: ", err)
	}
}

// consumeTelemetry reads raw telemetry from Kafka and stores each reading in MongoDB.
func consumeTelemetry() {
	consumer, err := kafka.NewConsumer(&kafka.ConfigMap{
		"bootstrap.servers": "agrinode-kafka:9092",
		"group.id":          "agrinode-analytics-group",
		"auto.offset.reset": "earliest",
	})
	if err != nil {
		log.Fatal("failed to create kafka consumer: ", err)
	}
	defer consumer.Close()

	if err := consumer.SubscribeTopics([]string{"raw-telemetry-stream"}, nil); err != nil {
		log.Fatal("failed to subscribe to raw-telemetry-stream: ", err)
	}
	log.Println("analytics listening on kafka topic raw-telemetry-stream...")

	for {
		msg, err := consumer.ReadMessage(-1)
		if err != nil {
			log.Printf("kafka read error: %v", err)
			continue
		}

		var raw rawReading
		if err := json.Unmarshal(msg.Value, &raw); err != nil {
			log.Printf("json parse error: %v", err)
			continue
		}

		reading := SensorData{
			Temperature:  raw.Temperature,
			Humidity:     raw.Humidity,
			SoilMoisture: raw.SoilMoisture,
			Timestamp:    time.Now().UTC(),
		}

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err = collection.InsertOne(ctx, reading)
		cancel()
		if err != nil {
			log.Printf("mongo insert failed: %v", err)
		}
	}
}

// getTelemetryHistory returns the latest 20 readings, newest first
func getTelemetryHistory(w http.ResponseWriter, r *http.Request) {
	// Add CORS headers so a React frontend running on a different port can access this API
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Content-Type", "application/json")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Sort by timestamp descending (-1) to get the newest data first
	findOptions := options.Find()
	findOptions.SetSort(bson.D{{Key: "timestamp", Value: -1}})
	findOptions.SetLimit(20)

	// Empty bson.D{} means "match everything"
	cursor, err := collection.Find(ctx, bson.D{}, findOptions)
	if err != nil {
		http.Error(w, "Failed to fetch data", http.StatusInternalServerError)
		return
	}
	defer cursor.Close(ctx)

	var results []SensorData
	if err = cursor.All(ctx, &results); err != nil {
		http.Error(w, "Failed to decode data", http.StatusInternalServerError)
		return
	}

	// If the database is completely empty, return an empty array instead of null
	if results == nil {
		results = []SensorData{}
	}

	// Send the JSON response back to the browser/frontend
	json.NewEncoder(w).Encode(results)
}
