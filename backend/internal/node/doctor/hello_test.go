package doctor

import (
	"context"
	"testing"

	"agent-farm/internal/node/client"
	"agent-farm/internal/node/nodetest"
	"agent-farm/internal/protocol"
)

func TestSendHelloNewFarmIsOneHello(t *testing.T) {
	d := deps(t, true, true)
	fake := nodetest.New()
	defer fake.Close()
	fake.FarmSlots = 3
	c := client.New(fake.URL, nodetest.Key, "t")
	req := HelloRequest(d.Cfg, d.Paths, d.State, "v", 0, 8, 16384, false, d.Now())
	resp, sent, legacy, err := SendHello(context.Background(), c, req, func() int { return 4 })
	if err != nil || legacy || resp.Slots != 3 || sent.Slots != 0 || fake.HelloCount() != 1 {
		t.Fatalf("%v legacy=%v %+v sent=%d hellos=%d", err, legacy, resp, sent.Slots, fake.HelloCount())
	}
}

// Amendment 2: a farm that answers no slot count takes the number in the hello as
// the total, so a second hello carries the number computed locally.
func TestSendHelloOldFarmGetsTheLocalNumberInASecondHello(t *testing.T) {
	d := deps(t, true, true)
	fake := nodetest.New()
	defer fake.Close()
	fake.OldServer = true
	c := client.New(fake.URL, nodetest.Key, "t")
	req := HelloRequest(d.Cfg, d.Paths, d.State, "v", 0, 8, 16384, false, d.Now())
	resp, sent, legacy, err := SendHello(context.Background(), c, req, func() int { return 4 })
	if err != nil || !legacy || resp.Slots != 0 || sent.Slots != 4 || fake.HelloCount() != 2 {
		t.Fatalf("%v legacy=%v %+v sent=%d hellos=%d", err, legacy, resp, sent.Slots, fake.HelloCount())
	}
	if h := fake.Hellos; h[0].Slots != 0 || h[1].Slots != 4 || h[1].Revision != protocol.Revision {
		t.Fatalf("%+v", h)
	}
	// a worker with an explicit number sends it once, even to an old farm
	req.Slots = 2
	_, sent, legacy, err = SendHello(context.Background(), c, req, func() int { return 4 })
	if err != nil || legacy || sent.Slots != 2 || fake.HelloCount() != 3 {
		t.Fatalf("%v %v %d %d", err, legacy, sent.Slots, fake.HelloCount())
	}
}
