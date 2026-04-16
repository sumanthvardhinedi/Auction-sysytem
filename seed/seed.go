package main

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	connStr := "postgres://postgres:postgres@localhost:5432/auction_core?sslmode=disable"
	db, err := pgxpool.New(context.Background(), connStr)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	rand.Seed(time.Now().UnixNano())

	auctionHouses := make([]string, 0, 5)
	for i := 1; i <= 5; i++ {
		var id string
		err = db.QueryRow(ctx, `INSERT INTO auction_houses (name, slug, buyer_premium_pct) VALUES ($1,$2,$3) RETURNING id`,
			fmt.Sprintf("Auction House %d", i), fmt.Sprintf("house-%d", i), 0.12+rand.Float64()*0.08).Scan(&id)
		if err == nil {
			auctionHouses = append(auctionHouses, id)
		}
	}

	auctionIDs := make([]string, 0, 20)
	for i := 1; i <= 20; i++ {
		var id string
		house := auctionHouses[i%len(auctionHouses)]
		start := time.Now().Add(time.Duration(i) * time.Hour * -1)
		end := start.Add(3 * time.Hour)
		status := "live"
		if i%3 == 0 {
			status = "scheduled"
		}
		err = db.QueryRow(ctx, `INSERT INTO auctions (auction_house_id,title,status,scheduled_start,scheduled_end,actual_start)
		                        VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
			house, fmt.Sprintf("Catalog %02d", i), status, start, end, start).Scan(&id)
		if err == nil {
			auctionIDs = append(auctionIDs, id)
		}
	}

	bidderIDs := make([]string, 0, 500)
	for i := 1; i <= 500; i++ {
		id := uuid.NewString()
		_, _ = db.Exec(ctx, `INSERT INTO bidders (id, email, display_name, verification_tier) VALUES ($1,$2,$3,$4)`,
			id, fmt.Sprintf("bidder%03d@test.com", i), fmt.Sprintf("Bidder %03d", i), "verified")
		bidderIDs = append(bidderIDs, id)
	}

	lotIDs := make([]string, 0, 200)
	for i := 1; i <= 200; i++ {
		auctionID := auctionIDs[i%len(auctionIDs)]
		starting := int64(5000 + rand.Intn(40000))
		var lotID string
		err = db.QueryRow(ctx, `INSERT INTO lots (auction_id, lot_number, title, category, starting_bid, current_bid, reserve_price, status, currency, closing_at)
		                        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
			auctionID, fmt.Sprintf("%d", i), fmt.Sprintf("Lot %d", i), []string{"art", "coins", "watches", "furniture"}[i%4],
			starting, starting, starting+int64(rand.Intn(20000)), "open", "USD", time.Now().Add(time.Duration(3+i%20)*time.Minute)).Scan(&lotID)
		if err == nil {
			lotIDs = append(lotIDs, lotID)
			for j := 0; j < 5; j++ {
				bidderID := bidderIDs[(i+j)%len(bidderIDs)]
				_, _ = db.Exec(ctx, `INSERT INTO auction_registrations (auction_id, bidder_id, is_eligible) VALUES ($1,$2,TRUE) ON CONFLICT DO NOTHING`, auctionID, bidderID)
			}
		}
	}

	for i := 0; i < 2000; i++ {
		lotID := lotIDs[i%len(lotIDs)]
		bidderID := bidderIDs[rand.Intn(len(bidderIDs))]
		amount := int64(5000 + rand.Intn(200000))
		bidType := "live"
		if i%7 == 0 {
			bidType = "proxy"
		}
		_, _ = db.Exec(ctx, `INSERT INTO bids (lot_id,bidder_id,bid_type,amount,max_amount,status)
		                     VALUES ($1,$2,$3,$4,$5,'accepted')`,
			lotID, bidderID, bidType, amount, amount+int64(rand.Intn(15000)))
	}

	fmt.Println("Seed complete: houses=5 auctions=20 lots=200 bidders=500 bids=2000")
}
