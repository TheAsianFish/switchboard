//go:build js && wasm

// Command wasm is the gateway's cache and router for the showcase page. It
// defines globalThis.switchboard with two functions, lookup and route,
// each taking and returning JSON (see internal/demo). A failure comes back
// as {"error": "..."}.
package main

import (
	"context"
	"encoding/json"
	"syscall/js"

	"github.com/TheAsianFish/switchboard/internal/demo"
)

func main() {
	js.Global().Set("switchboard", js.ValueOf(map[string]any{
		"lookup": handler(demo.Lookup),
		"route":  handler(demo.Route),
	}))
	select {} // the functions live as long as the page
}

func handler[Req, Res any](f func(context.Context, Req) (Res, error)) js.Func {
	return js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeString {
			return failure("want one JSON string")
		}
		var req Req
		if err := json.Unmarshal([]byte(args[0].String()), &req); err != nil {
			return failure(err.Error())
		}
		res, err := f(context.Background(), req)
		if err != nil {
			return failure(err.Error())
		}
		b, err := json.Marshal(res)
		if err != nil {
			return failure(err.Error())
		}
		return string(b)
	})
}

func failure(msg string) string {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return string(b)
}
