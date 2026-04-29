package db

import (
	"crypto/tls"
	"log"
	"os"

	"github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

var (
	DB  *gorm.DB
	RDB *redis.Client
)

func InitDB() {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Println("DATABASE_URL is not set")
	} else {
		db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
		if err != nil {
			log.Fatalf("Failed to connect to NeonDB: %v", err)
		}
		DB = db

		// Migrate the schema
		err = DB.AutoMigrate(&Conversation{}, &Message{})
		if err != nil {
			log.Fatalf("Failed to auto migrate: %v", err)
		}
		log.Println("Successfully connected to NeonDB and migrated schema")
	}

	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		log.Println("REDIS_URL is not set")
	} else {
		opt, err := redis.ParseURL(redisURL)
		if err != nil {
			log.Fatalf("Failed to parse REDIS_URL: %v", err)
		}
		opt.TLSConfig = &tls.Config{InsecureSkipVerify: true}

		rdb := redis.NewClient(opt)
		RDB = rdb
		log.Println("Successfully connected to Upstash Redis")
	}
}
