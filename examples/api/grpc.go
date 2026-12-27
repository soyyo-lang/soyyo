package main

import (
	_ "embed"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/soyyo-lang/soyyo/internal/grpcdemo"
)

//go:embed shop/v1/orders.proto
var ordersProto string

// startGRPC offers the same orders over gRPC: see shop/v1/orders.proto.
func startGRPC(create func(order) order, find func(int) (order, bool)) *grpcdemo.Server {
	asProto := func(o order) map[string]any {
		return map[string]any{"id": o.ID, "item": o.Item, "quantity": o.Quantity, "total": o.Total, "status": strings.ToUpper(o.Status), "created_at": o.CreatedAt}
	}
	private := func(h grpcdemo.Handler) grpcdemo.Handler {
		return func(r *http.Request, in map[string]any, send func(any) error) error {
			if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer tok-") {
				return &grpcdemo.Status{Code: 16, Message: "not authorized"}
			}
			return h(r, in, send)
		}
	}
	get := func(in map[string]any) (order, error) {
		var id int
		fmt.Sscan(fmt.Sprint(in["id"]), &id)
		if o, ok := find(id); ok {
			return o, nil
		}
		return order{}, &grpcdemo.Status{Code: 5, Message: fmt.Sprintf("no order %d", id)}
	}
	s, err := grpcdemo.New(map[string]string{"shop/v1/orders.proto": ordersProto}, map[string]grpcdemo.Handler{
		"shop.v1.Orders/Create": private(func(_ *http.Request, in map[string]any, send func(any) error) error {
			o := order{Item: in["item"].(string), Quantity: int(in["quantity"].(float64))}
			if o.Item == "" || o.Quantity < 1 {
				return &grpcdemo.Status{Code: 3, Message: "item and quantity are required"}
			}
			return send(asProto(create(o)))
		}),
		"shop.v1.Orders/Get": private(func(_ *http.Request, in map[string]any, send func(any) error) error {
			o, err := get(in)
			if err != nil {
				return err
			}
			return send(asProto(o))
		}),
		"shop.v1.Orders/Watch": private(func(_ *http.Request, in map[string]any, send func(any) error) error {
			for last := ""; ; time.Sleep(20 * time.Millisecond) {
				o, err := get(in)
				if err != nil {
					return err
				}
				if o.Status != last {
					if err := send(asProto(o)); err != nil {
						return err
					}
				}
				if last = o.Status; last == "paid" {
					return nil
				}
			}
		}),
	}, "v1")
	if err != nil {
		log.Fatal(err)
	}
	return s
}
