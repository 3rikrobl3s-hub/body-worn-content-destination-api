// Command hq-ingest is the on-prem companion for ACAP cameras.
// It accepts the MQTT-shaped JSON over HTTPS so a lab can run without a broker.
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/AxisCommunications/body-worn-integration-api/acaplink/hq"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8090", "listen address")
	flag.Parse()
	svc := hq.NewService()
	log.Printf("hq ingest listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, svc.Handler()))
}
