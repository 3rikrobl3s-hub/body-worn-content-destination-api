// Command watchfloor is the headquarters triage service.
// Cameras post Object Analytics events here. No site appliance is required.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"

	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/api"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/triage"
	"github.com/AxisCommunications/body-worn-integration-api/watchfloor/uplink"
)

func main() {
	addr := flag.String("addr", env("WATCHFLOOR_ADDR", ":8088"), "listen address")
	demo := flag.Bool("demo", false, "seed the Northline floor and use the demonstration ranker")
	flag.Parse()

	mode := env("WATCHFLOOR_REASONER", "off")
	if *demo {
		mode = "demo"
	}
	deployment := env("WATCHFLOOR_DEPLOYMENT", "Northline Protective")
	admin := env("WATCHFLOOR_ADMIN_TOKEN", "dev-admin")

	store := triage.NewStore()
	sched := uplink.New()
	var (
		agent *triage.Agent
		err   error
	)
	switch mode {
	case "demo":
		agent, err = triage.SeedDemo(store, sched)
		if err != nil {
			log.Fatal(err)
		}
	case "vlm":
		agent = triage.NewAgent(store, sched, triage.VLM{
			Endpoint: env("WATCHFLOOR_VLM_ENDPOINT", ""),
			Model:    env("WATCHFLOOR_VLM_MODEL", "gpt-4o"),
			APIKey:   os.Getenv("WATCHFLOOR_VLM_API_KEY"),
		})
	default:
		mode = "off"
		agent = triage.NewAgent(store, sched, triage.UnavailableReasoner{})
	}

	srv := &api.Server{
		Store:        store,
		Agent:        agent,
		Sched:        sched,
		AdminToken:   admin,
		ReasonerName: mode,
		Demo:         mode == "demo",
		Deployment:   deployment,
	}
	log.Printf("watchfloor listening on %s deployment=%q reasoner=%s", *addr, deployment, mode)
	if mode == "demo" {
		log.Printf("demo dispatchers: demo-supervisor, demo-harbor, demo-metro")
		log.Printf("demo ingest keys: demo-ingest-harbor, demo-ingest-metro")
	}
	if admin == "dev-admin" {
		log.Printf("admin token is the default dev-admin; set WATCHFLOOR_ADMIN_TOKEN")
	}
	if err := http.ListenAndServe(*addr, srv.Handler()); err != nil {
		log.Fatal(err)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
