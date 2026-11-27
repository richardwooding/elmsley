// Command fake-payments is a stand-in payments API for trying the refunds
// example: POST /refunds returns a payment reference.
//
//	go run ./examples/refunds/fake-payments [-addr localhost:8090]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"sync/atomic"
)

func main() {
	addr := flag.String("addr", "localhost:8090", "address to listen on")
	flag.Parse()
	var next atomic.Int64
	next.Store(1000)
	http.HandleFunc("POST /refunds", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OrderID float64 `json:"orderId"`
			Amount  float64 `json:"amount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Amount <= 0 {
			http.Error(w, `{"error":"orderId and a positive amount are required"}`, http.StatusBadRequest)
			return
		}
		id := fmt.Sprintf("pay_%d", next.Add(1))
		log.Printf("refund %s: order %.0f, amount %.2f", id, req.OrderID, req.Amount)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": id, "status": "paid"})
	})
	log.Printf("fake payments API at http://%s", *addr)
	log.Fatal(http.ListenAndServe(*addr, nil))
}
