package dto

import (
	"encoding/json"
	"testing"
)

func TestCustomMenuRemarkRoundTrip(t *testing.T) {
	raw := `[{"id":"recharge","label":"充值","remark":"联系在线客服免手续费","visibility":"user"},{"id":"old","label":"旧菜单","visibility":"admin"}]`
	items := ParseCustomMenuItems(raw)
	if len(items) != 2 || items[0].Remark != "联系在线客服免手续费" || items[1].Remark != "" {
		t.Fatalf("unexpected menu items: %#v", items)
	}
	data, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip []CustomMenuItem
	if err := json.Unmarshal(data, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip[0].Remark != items[0].Remark {
		t.Fatal("remark lost during serialization")
	}
	visible := ParseUserVisibleMenuItems(string(data))
	if len(visible) != 1 || visible[0].Remark != items[0].Remark {
		t.Fatal("user-visible remark lost")
	}
}
