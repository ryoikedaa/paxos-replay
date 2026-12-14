package trace

import (
	"strings"
	"testing"
)

func TestParseHappy(t *testing.T) {
	raw := []byte(`{
	  "version": 1,
	  "id": "demo",
	  "bounds": {"max_steps": 20},
	  "events": [
	    {"seq": 1, "type": "submit", "client_id": "c1", "request_id": "q1", "leader": "r1", "op": {"type": "put", "key": "k", "value": "a"}}
	  ],
	  "expect": {"assertions": [
	    {"id": "kv", "type": "kv_equal", "key": "k", "value": "a"}
	  ]}
	}`)
	tr, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if tr.ID != "demo" || len(tr.Events) != 1 {
		t.Fatalf("parsed %+v", tr)
	}
}

func TestParseRejects(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "unknown event",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"explode"}],"expect":{"assertions":[]}}`,
			want: "unknown event",
		},
		{
			name: "unknown field",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"restart","actor":"r1","nope":true}],"expect":{"assertions":[]}}`,
			want: "unknown field",
		},
		{
			name: "seq gap",
			body: `{"version":1,"id":"x","events":[{"seq":2,"type":"restart","actor":"r1"}],"expect":{"assertions":[]}}`,
			want: "seq",
		},
		{
			name: "duplicate seq",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"restart","actor":"r1"},{"seq":1,"type":"restart","actor":"r2"}],"expect":{"assertions":[]}}`,
			want: "seq",
		},
		{
			name: "bad op",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"submit","client_id":"c","request_id":"q","leader":"r1","op":{"type":"delete","key":"k"}}],"expect":{"assertions":[]}}`,
			want: "unknown op",
		},
		{
			name: "get with value",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"submit","client_id":"c","request_id":"q","leader":"r1","op":{"type":"get","key":"k","value":"z"}}],"expect":{"assertions":[]}}`,
			want: "does not take a value",
		},
		{
			name: "missing select",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"deliver"}],"expect":{"assertions":[]}}`,
			want: "requires select",
		},
		{
			name: "version",
			body: `{"version":2,"id":"x","events":[{"seq":1,"type":"restart","actor":"r1"}],"expect":{"assertions":[]}}`,
			want: "version",
		},
		{
			name: "trailing",
			body: `{"version":1,"id":"x","events":[{"seq":1,"type":"restart","actor":"r1"}],"expect":{"assertions":[]}}{"extra":true}`,
			want: "trailing",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.body))
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
		})
	}
}
