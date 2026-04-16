package db

import (
	"context"
	"log"
	"os"

	"github.com/redis/go-redis/v9"
)

var RDB *redis.Client
var Ctx = context.Background()

func InitRedis() {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "localhost:6379"
	}
	RDB = redis.NewClient(&redis.Options{
		Addr: addr,
	})

	_, err := RDB.Ping(Ctx).Result()
	if err != nil {
		panic(err)
	}
	log.Println("Connected to Redis ✅")
}

func CloseRedis() {
	if RDB != nil {
		_ = RDB.Close()
	}
}
