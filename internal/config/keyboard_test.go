package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestKeyboardJSON(t *testing.T) {
	want := Keyboard{Preset: "gmail", Custom: map[string][]string{"mail.star": {}, "mail.trash": {"D", "CmdOrCtrl+E"}}}
	b, err := json.Marshal(AppConfig{Keyboard: want})
	if err != nil {
		t.Fatal(err)
	}
	var got AppConfig
	if err := json.Unmarshal(b, &got); err != nil || !got.Keyboard.Equal(want) {
		t.Fatalf("round trip: %v %+v", err, got.Keyboard)
	}
	for in, want := range map[string]Keyboard{
		`{"custom":{"a":"D","b":7,"c":null,"d":["J"],"e":[1]}}`: {Custom: map[string][]string{"a": {"D"}, "d": {"J"}}},
		`{"preset":3,"custom":{"a":"D"}}`:                       {Custom: map[string][]string{"a": {"D"}}},
		`{"preset":"gmail","custom":[]}`:                        {Preset: "gmail"},
		`"gmail"`:                                               {},
		`null`:                                                  {},
	} {
		var k Keyboard
		if err := json.Unmarshal([]byte(in), &k); err != nil || !reflect.DeepEqual(k, want) {
			t.Errorf("%s: %v %+v", in, err, k)
		}
	}
	if b, _ := json.Marshal(AppConfig{}); string(b) != "{}" && json.Valid(b) {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if _, there := m["keyboard"]; there {
			t.Errorf("an unused keyboard entry is written: %s", b)
		}
	}
}
