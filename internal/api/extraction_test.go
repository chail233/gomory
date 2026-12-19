package api

import (
	"testing"
)

func TestEverydayEntityTypes(t *testing.T) {
	facts, types, err := decodeExtraction(`{
		"entities":[
			{"id":1,"name":"小林","type":"Person"},
			{"id":2,"name":"笨笨","type":"Animal"},
			{"id":3,"name":"机械键盘","type":"Item"},
			{"id":4,"name":"程序员","type":"Occupation"},
			{"id":5,"name":"日语","type":"Language"}
		],
		"memories":[
			{"subject":1,"relation":"饲养","object":2},
			{"subject":1,"relation":"喜欢","object":3},
			{"subject":1,"relation":"是","object":4},
			{"subject":1,"relation":"学习","object":5}
		]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts) != 4 || types["笨笨"] != "Animal" || types["机械键盘"] != "Item" ||
		types["程序员"] != "Occupation" || types["日语"] != "Language" {
		t.Fatalf("unexpected types %v or facts %v", types, facts)
	}
}

func TestUnknownEntityTypeIsDroppedAtExtraction(t *testing.T) {
	facts, types, err := decodeExtraction(`{
		"entities":[{"id":1,"name":"A","type":"Person"},{"id":2,"name":"X","type":"Other"}],
		"memories":[{"subject":1,"relation":"喜欢","object":2}]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := types["X"]; ok || len(facts) != 0 {
		t.Fatalf("unexpected types %v or facts %v", types, facts)
	}
}

func TestRejectMalformedExtraction(t *testing.T) {
	for _, response := range []string{
		`[{"subject":"A","relation":"喜欢","object":"B"}]`, `{}`, `{"entities":[],"memories":null}`,
		`{"entities":[],"memories":[{"subject":"A","relation":"喜欢","object":"B"}]}`,
	} {
		if _, _, err := decodeExtraction(response); err == nil {
			t.Errorf("accepted %s", response)
		}
	}
	if facts, _, err := decodeExtraction(`{"entities":[],"memories":[]}`); err != nil || len(facts) != 0 {
		t.Fatalf("empty extraction: %v, %v", facts, err)
	}
}
