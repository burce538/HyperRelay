package main

import (
	"encoding/json"
	"flag"
	"io"
	"hyperrelay/internal/node/agent"
)

func runTrafficMigration(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("traffic-migrate", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	from := flags.String("from", "", "Stopped source state directory")
	to := flags.String("to", "", "Stopped destination state directory")
	if e := flags.Parse(args); e != nil {
		return e
	}
	result, e := agent.MigrateTrafficState(*from, *to)
	if e != nil {
		return e
	}
	return json.NewEncoder(out).Encode(result)
}
