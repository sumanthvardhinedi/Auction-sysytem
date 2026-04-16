package ws

import (
	"context"
	"net/http"
	"time"

	"auction-core/internal/db"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

var upgrader = websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}

func AuctionFeedHandler(w http.ResponseWriter, r *http.Request) {
	auctionID := chi.URLParam(r, "id")
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pubsub := db.RDB.Subscribe(ctx, "auction:"+auctionID)
	defer pubsub.Close()
	go pingLoop(conn, cancel)

	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-ch:
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(msg.Payload)); err != nil {
				return
			}
		}
	}
}
func PublishAuctionEvent(ctx context.Context, auctionID, payload string) {
	if db.RDB == nil {
		return // 👈 skip in tests
	}
	_ = db.RDB.Publish(ctx, "auction:"+auctionID, payload).Err()
}
func pingLoop(conn *websocket.Conn, cancel context.CancelFunc) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for range t.C {
		_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := conn.WriteControl(websocket.PingMessage, []byte("hb"), time.Now().Add(5*time.Second)); err != nil {
			cancel()
			return
		}
	}
}
