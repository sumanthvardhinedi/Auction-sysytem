package metrics

import "github.com/prometheus/client_golang/prometheus"

var (
	BidsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "bids_total",
			Help: "Total number of processed bids by status.",
		},
		[]string{"status"},
	)
	BidProcessingDuration = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "bid_processing_duration_seconds",
			Help:    "Bid processing duration in seconds.",
			Buckets: prometheus.DefBuckets,
		},
	)
	AntiSnipeTriggersTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "anti_snipe_triggers_total",
			Help: "Total anti-snipe extensions triggered.",
		},
	)
	SettlementInvoicesTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "settlement_invoices_total",
			Help: "Total settlement invoice transitions by status.",
		},
		[]string{"status"},
	)
)

func init() {
	prometheus.MustRegister(BidsTotal, BidProcessingDuration, AntiSnipeTriggersTotal, SettlementInvoicesTotal)
}
