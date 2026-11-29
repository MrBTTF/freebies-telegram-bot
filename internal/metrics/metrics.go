package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	LinksRequests = promauto.NewCounter(prometheus.CounterOpts{
		Name: "game_freebies_links_requests",
		Help: "The number of latest requests to fetch links",
	})
	FetchedRequests = promauto.NewCounter(prometheus.CounterOpts{
		Name: "game_freebies_links_fetched",
		Help: "The number of fetched links",
	})
	FreebieDeliveries = promauto.NewCounter(prometheus.CounterOpts{
		Name: "game_freebies_freebie_deliveries",
		Help: "The number of latest freebie links delivered to users",
	})
	CurrentSubscribers = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "game_freebies_current_subscribers",
		Help: "The current number of subscribers",
	})
)
