// Package jsonschema provides very simple functionality for representing a JSON schema as a
// (nested) struct. This struct can be used with the chat completion "function call" feature.
// For more complicated schemas, it is recommended to use a dedicated JSON schema library
// and/or pass in the schema in []byte format.
package jsonschema

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

type DataType string

const (
	Object  DataType = "object"
	Number  DataType = "number"
	Integer DataType = "integer"
	String  DataType = "string"
	Array   DataType = "array"
	Null    DataType = "null"
	Boolean DataType = "boolean"
)

// Definition is a struct for describing a JSON Schema.
// It is fairly limited, and you may have better luck using a third-party library.
type Definition struct {
	// Type specifies the data type of the schema.
	Type DataType `json:"type,omitempty"`
	// Description is the description of the schema.
	Description string `json:"description,omitempty"`
	// Enum is used to restrict a value to a fixed set of values. It must be an array with at least
	// one element, where each element is unique. You will probably only use this with strings.
	Enum []string `json:"enum,omitempty"`
	// Properties describes the properties of an object, if the schema type is Object.
	Properties map[string]Definition `json:"properties,omitempty"`
	// Required specifies which properties are required, if the schema type is Object.
	Required []string `json:"required,omitempty"`
	// Items specifies which data type an array contains, if the schema type is Array.
	Items *Definition `json:"items,omitempty"`
	// AdditionalProperties is used to control the handling of properties in an object
	// that are not explicitly defined in the properties section of the schema. example:
	// additionalProperties: true
	// additionalProperties: false
	// additionalProperties: jsonschema.Definition{Type: jsonschema.String}
	AdditionalProperties any `json:"additionalProperties,omitempty"`
	// Whether the schema is nullable or not.
	Nullable bool `json:"nullable,omitempty"`

	// Ref Reference to a definition in $defs or external schema.
	Ref string `json:"$ref,omitempty"`
	// Defs A map of reusable schema definitions.
	Defs map[string]Definition `json:"$defs,omitempty"`
	// AnyOf validates a value against a union of subschemas: it is valid if it
	// matches at least one of them. Commonly emitted for nullable/optional fields,
	// e.g. `anyOf: [{"type": "string"}, {"type": "null"}]`.
	AnyOf []Definition `json:"anyOf,omitempty"`
}

func (d *Definition) MarshalJSON() ([]byte, error) {
	if d.Properties == nil {
		d.Properties = make(map[string]Definition)
	}
	type Alias Definition
	return json.Marshal(struct {
		Alias
	}{
		Alias: (Alias)(*d),
	})
}

func (d *Definition) Unmarshal(content string, v any) error {
	return VerifySchemaAndUnmarshal(*d, []byte(content), v)
}

func GenerateSchemaForType(v any) (*Definition, error) {
	var defs = make(map[string]Definition)
	def, err := reflectSchema(reflect.TypeOf(v), defs)
	if err != nil {
		return nil, err
	}
	// If the schema has a root $ref, resolve it by:
	// 1. Extracting the key from the $ref.
	// 2. Detaching the referenced definition from $defs.
	// 3. Checking for self-references in the detached definition.
	//    - If a self-reference is found, restore the original $defs structure.
	// 4. Flattening the referenced definition into the root schema.
	// 5. Clearing the $ref field in the root schema.
	if def.Ref != "" {
		origRef := def.Ref
		key := strings.TrimPrefix(origRef, "#/$defs/")
		if root, ok := defs[key]; ok {
			delete(defs, key)
			root.Defs = defs
			if containsRef(root, origRef) {
				root.Defs = nil
				defs[key] = root
			}
			*def = root
		}
		def.Ref = ""
	}
	def.Defs = defs
	return def, nil
}

func reflectSchema(t reflect.Type, defs map[string]Definition) (*Definition, error) {
	var d Definition
	switch t.Kind() {
	case reflect.String:
		d.Type = String
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		d.Type = Integer
	case reflect.Float32, reflect.Float64:
		d.Type = Number
	case reflect.Bool:
		d.Type = Boolean
	case reflect.Slice, reflect.Array:
		d.Type = Array
		items, err := reflectSchema(t.Elem(), defs)
		if err != nil {
			return nil, err
		}
		d.Items = items
	case reflect.Struct:
		if t.Name() != "" {
			if _, ok := defs[t.Name()]; !ok {
				defs[t.Name()] = Definition{}
				object, err := reflectSchemaObject(t, defs)
				if err != nil {
					return nil, err
				}
				defs[t.Name()] = *object
			}
			return &Definition{Ref: "#/$defs/" + t.Name()}, nil
		}
		d.Type = Object
		d.AdditionalProperties = false
		object, err := reflectSchemaObject(t, defs)
		if err != nil {
			return nil, err
		}
		d = *object
	case reflect.Pointer:
		definition, err := reflectSchema(t.Elem(), defs)
		if err != nil {
			return nil, err
		}
		d = *definition
	case reflect.Invalid, reflect.Uintptr, reflect.Complex64, reflect.Complex128,
		reflect.Chan, reflect.Func, reflect.Interface, reflect.Map,
		reflect.UnsafePointer:
		return nil, fmt.Errorf("unsupported type: %s", t.Kind().String())
	default:
	}
	return &d, nil
}

func reflectSchemaObject(t reflect.Type, defs map[string]Definition) (*Definition, error) {
	var d = Definition{
		Type:                 Object,
		AdditionalProperties: false,
	}
	fields, err := collectObjectFields(t, defs, map[reflect.Type]bool{}, 0, false)
	if err != nil {
		return nil, err
	}
	properties := make(map[string]Definition)
	var requiredFields []string
	for i, f := range fields {
		if dominantField(fields, f.name) != i {
			continue
		}
		properties[f.name] = f.definition
		if f.required {
			requiredFields = append(requiredFields, f.name)
		}
	}
	d.Required = requiredFields
	d.Properties = properties
	return &d, nil
}

// objectField is a candidate property of an object schema, either declared on
// the struct itself or promoted from an embedded struct.
type objectField struct {
	name       string
	definition Definition
	required   bool
	tagged     bool // the name comes from a json tag
	depth      int  // embedding depth; 0 for fields declared on the struct
}

// collectObjectFields lists the fields of t followed by the fields promoted
// from its embedded structs. encoding/json promotes these fields into the
// enclosing object, so the schema has to describe them inline too. visiting
// holds the struct types on the current embedding path: an embedded type that
// is already on it is skipped, as in encoding/json, so that recursive
// embedding terminates. optional is set below a pointer embedding, which may
// be nil, so its fields are never required.
func collectObjectFields(
	t reflect.Type,
	defs map[string]Definition,
	visiting map[reflect.Type]bool,
	depth int,
	optional bool,
) ([]objectField, error) {
	visiting[t] = true
	defer delete(visiting, t)

	var fields []objectField
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if _, promoted := promotedStructType(field); promoted || !field.IsExported() {
			continue
		}
		jsonTag := field.Tag.Get("json")
		var required = true
		switch {
		case jsonTag == "-":
			continue
		case jsonTag == "":
			jsonTag = field.Name
		case strings.HasSuffix(jsonTag, ",omitempty"):
			jsonTag = strings.TrimSuffix(jsonTag, ",omitempty")
			required = false
		}

		item, err := reflectSchema(field.Type, defs)
		if err != nil {
			return nil, err
		}
		description := field.Tag.Get("description")
		if description != "" {
			item.Description = description
		}
		enum := field.Tag.Get("enum")
		if enum != "" {
			item.Enum = strings.Split(enum, ",")
		}

		if n := field.Tag.Get("nullable"); n != "" {
			nullable, _ := strconv.ParseBool(n)
			item.Nullable = nullable
		}

		if s := field.Tag.Get("required"); s != "" {
			required, _ = strconv.ParseBool(s)
		}
		fields = append(fields, objectField{
			name:       jsonTag,
			definition: *item,
			required:   required && !optional,
			tagged:     field.Tag.Get("json") != "",
			depth:      depth,
		})
	}
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		embeddedType, ok := promotedStructType(field)
		if !ok || visiting[embeddedType] {
			continue
		}
		promoted, err := collectObjectFields(
			embeddedType, defs, visiting, depth+1,
			optional || field.Type.Kind() == reflect.Pointer,
		)
		if err != nil {
			return nil, err
		}
		fields = append(fields, promoted...)
	}
	return fields, nil
}

// dominantField returns the index in fields of the field that wins the JSON
// name, or -1 if there is none. Like encoding/json, the shallowest field wins;
// among fields at the same depth a single tagged one wins; otherwise the name
// is ambiguous and all of them are dropped.
func dominantField(fields []objectField, name string) int {
	minDepth := -1
	for _, f := range fields {
		if f.name == name && (minDepth < 0 || f.depth < minDepth) {
			minDepth = f.depth
		}
	}
	winner, count, taggedWinner, taggedCount := -1, 0, -1, 0
	for i, f := range fields {
		if f.name != name || f.depth != minDepth {
			continue
		}
		winner, count = i, count+1
		if f.tagged {
			taggedWinner, taggedCount = i, taggedCount+1
		}
	}
	switch {
	case count == 1:
		return winner
	case taggedCount == 1:
		return taggedWinner
	default:
		return -1
	}
}

// promotedStructType reports whether field is an embedded struct (or pointer
// to struct) without a JSON name, whose fields encoding/json promotes into the
// enclosing object, and returns the struct type.
func promotedStructType(field reflect.StructField) (reflect.Type, bool) {
	if !field.Anonymous {
		return nil, false
	}
	tag := field.Tag.Get("json")
	if tag == "-" {
		return nil, false
	}
	if name, _, _ := strings.Cut(tag, ","); name != "" {
		return nil, false
	}
	t := field.Type
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, false
	}
	return t, true
}

func containsRef(def Definition, targetRef string) bool {
	if def.Ref == targetRef {
		return true
	}

	for _, d := range def.Defs {
		if containsRef(d, targetRef) {
			return true
		}
	}

	for _, prop := range def.Properties {
		if containsRef(prop, targetRef) {
			return true
		}
	}

	if def.Items != nil && containsRef(*def.Items, targetRef) {
		return true
	}
	return false
}
