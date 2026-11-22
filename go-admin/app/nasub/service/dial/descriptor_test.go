package dial

import (
	"strings"
	"testing"
)

func TestNewAPIPresetParsesAndValidates(t *testing.T) {
	d, err := NewAPIDescriptor()
	if err != nil {
		t.Fatalf("the built-in new-api preset must always parse: %v", err)
	}
	if d.Dialect != "newapi" || d.Modules.Channels == nil || d.Modules.Logs == nil {
		t.Fatalf("preset shape: %+v", d)
	}
	if !d.HasModules() {
		t.Fatalf("preset must declare modules")
	}
}

func TestDescriptorRejectsUnknownKeys(t *testing.T) {
	bad := `{"version":1,"dialect":"x","auth":{"kind":"static","header":"A","prefix":"B"},
		"envelope":{"ok":"$.success","data":"$.data"},"codecs":{},"wat":1}`
	if _, err := ParseDescriptor([]byte(bad)); err == nil {
		t.Fatal("unknown keys must fail the parse")
	}
}

func TestDescriptorRejectsUnknownDialect(t *testing.T) {
	d := Descriptor{Version: 1, Dialect: "Bad Name"}
	if err := d.Validate(); err == nil || !strings.Contains(err.Error(), "lower-case") {
		t.Fatalf("dialect name check: %v", err)
	}
}

func TestDescriptorRejectsBadEnum(t *testing.T) {
	data := `{"version":1,"dialect":"x",
		"auth":{"kind":"static","header":"Authorization","prefix":"Bearer "},
		"envelope":{"ok":"$.success","data":"$.data"},
		"codecs":{"row":{"fields":{"status":{"from":"$.s","enum":{"":"enabled"}}}}}}`
	if _, err := ParseDescriptor([]byte(data)); err == nil {
		t.Fatal("empty enum keys must fail")
	}
}

func TestDescriptorRequiresCodecForRows(t *testing.T) {
	data := `{"version":1,"dialect":"x",
		"auth":{"kind":"static","header":"Authorization","prefix":"Bearer "},
		"envelope":{"ok":"$.success","data":"$.data"},
		"codecs":{},
		"modules":{"channels":{"list":{"method":"GET","path":"/c?p={{page}}","paging":"page",
			"rowsPath":"$.items","row":"ghost"},
			"get":{"method":"GET","path":"/c/:id","row":"ghost"},
			"create":{"method":"POST","path":"/c","body":{"a":"{{b"}}},
			"update":{"method":"PUT","path":"/c","body":{"a":"b"}},
			"delete":{"method":"DELETE","path":"/c/:id"},
			"setStatus":{"method":"POST","path":"/c/:id/status"}}}}`
	if _, err := ParseDescriptor([]byte(data)); err == nil {
		t.Fatal("an undefined row codec must fail")
	}
}

func TestCheckSecretPrefix(t *testing.T) {
	d, err := NewAPIDescriptor()
	if err != nil {
		t.Fatal(err)
	}
	base := "https://pool.example"
	drv, err := NewDriver(base, "nap_good", d, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := drv.CheckSecret("nap_good"); err != nil {
		t.Fatalf("good pat: %v", err)
	}
	if err := drv.CheckSecret("sk-bad"); err == nil {
		t.Fatal("a wrong prefix must be refused")
	}
}
