package jsonschema_test

import (
	"net"
	"testing"
	"time"

	"github.com/sashabaranov/go-openai/jsonschema"
)

type textID string

func (id textID) MarshalText() ([]byte, error) {
	return []byte(id), nil
}

type stringEncodedArgs struct {
	When time.Time `json:"when"`
	Data []byte    `json:"data"`
	Addr net.IP    `json:"addr"`
	ID   textID    `json:"id"`
	Name string    `json:"name"`
}

func TestStructToSchemaStringEncodedTypes(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(stringEncodedArgs{})
	if err != nil {
		t.Fatalf("GenerateSchemaForType returned an error: %v", err)
	}

	for _, name := range []string{"when", "data", "addr", "id"} {
		property, ok := schema.Properties[name]
		if !ok {
			t.Fatalf("property %q is missing from the schema", name)
		}
		if property.Type != jsonschema.String {
			t.Errorf("property %q has type %q, want %q", name, property.Type, jsonschema.String)
		}
	}

	if schema.Properties["name"].Type != jsonschema.String {
		t.Errorf("plain string property changed type")
	}
	if len(schema.Defs) != 0 {
		t.Errorf("string-encoded types left definitions behind: %v", schema.Defs)
	}
}
