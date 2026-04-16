package db

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var DB *pgxpool.Pool

func InitDB(connString string) {
	var err error
	cfg, cfgErr := pgxpool.ParseConfig(connString)
	if cfgErr != nil {
		log.Fatal("Unable to parse DB config:", cfgErr)
	}
	cfg.MaxConns = 30
	cfg.MinConns = 5
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute
	DB, err = pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		log.Fatal("Unable to connect to DB:", err)
	}

	err = DB.Ping(context.Background())
	if err != nil {
		log.Fatal("DB ping failed:", err)
	}

	log.Println("Connected to PostgreSQL ✅")
}

func CloseDB() {
	if DB != nil {
		DB.Close()
	}
}
