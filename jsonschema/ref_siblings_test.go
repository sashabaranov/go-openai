package jsonschema_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sashabaranov/go-openai/jsonschema"
)

// OpenAI Structured Outputs (strict: true) rejects a $ref that is accompanied
// by sibling keywords, so a field tag on a named struct type must never end up
// next to the $ref of that type.

type annotatedColorInfo struct {
	Name string `json:"name"`
	Hex  string `json:"hex"`
}

type annotatedPalette struct {
	Primary   annotatedColorInfo   `json:"primary" description:"The primary color"`
	Secondary *annotatedColorInfo  `json:"secondary" description:"The secondary color"`
	Plain     annotatedColorInfo   `json:"plain"`
	Shades    []annotatedColorInfo `json:"shades" description:"Other shades"`
}

func TestGenerateSchemaForType_AnnotatedRefIsInlined(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(annotatedPalette{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if schema.Ref != "" {
		t.Errorf("root schema should not be a reference, got %q", schema.Ref)
	}

	descriptions := map[string]string{
		"primary":   "The primary color",
		"secondary": "The secondary color",
	}
	for name, want := range descriptions {
		prop := schema.Properties[name]
		if prop.Ref != "" {
			t.Errorf("%s: expected the referenced definition to be inlined, got $ref %q", name, prop.Ref)
		}
		if prop.Description != want {
			t.Errorf("%s: description = %q, want %q", name, prop.Description, want)
		}
		if prop.Type != jsonschema.Object {
			t.Errorf("%s: type = %q, want %q", name, prop.Type, jsonschema.Object)
		}
		if _, ok := prop.Properties["hex"]; !ok {
			t.Errorf("%s: inlined definition is missing its properties: %+v", name, prop)
		}
		if prop.AdditionalProperties != false {
			t.Errorf("%s: additionalProperties = %v, want false", name, prop.AdditionalProperties)
		}
	}

	// Fields without tags keep using $ref, which stays the only keyword.
	plain := schema.Properties["plain"]
	if plain.Ref != "#/$defs/annotatedColorInfo" || plain.Description != "" {
		t.Errorf("plain: expected a bare $ref, got %+v", plain)
	}

	// A description on an array is a sibling of "type", not of the $ref in items.
	shades := schema.Properties["shades"]
	if shades.Description != "Other shades" || shades.Items == nil {
		t.Fatalf("shades: unexpected schema %+v", shades)
	}
	if shades.Items.Ref != "#/$defs/annotatedColorInfo" {
		t.Errorf("shades: items = %+v, want a bare $ref", *shades.Items)
	}

	if _, ok := schema.Defs["annotatedColorInfo"]; !ok {
		t.Error("expected defs to still contain annotatedColorInfo")
	}

	assertNoRefSiblings(t, schema)

	valid := map[string]any{
		"primary":   map[string]any{"name": "red", "hex": "#ff0000"},
		"secondary": map[string]any{"name": "blue", "hex": "#0000ff"},
		"plain":     map[string]any{"name": "green", "hex": "#00ff00"},
		"shades":    []any{map[string]any{"name": "white", "hex": "#ffffff"}},
	}
	if !jsonschema.Validate(*schema, valid) {
		t.Error("expected valid palette to validate against the generated schema")
	}
	invalid := map[string]any{
		"primary":   map[string]any{"name": "red"},
		"secondary": map[string]any{"name": "blue", "hex": "#0000ff"},
		"plain":     map[string]any{"name": "green", "hex": "#00ff00"},
		"shades":    []any{},
	}
	if jsonschema.Validate(*schema, invalid) {
		t.Error("expected palette with an incomplete primary color to fail validation")
	}
}

func TestGenerateSchemaForType_InlinedCopiesAreIndependent(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(annotatedPalette{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	primary := schema.Properties["primary"]
	if primary.Properties == nil {
		t.Fatalf("primary: expected the referenced definition to be inlined, got %+v", primary)
	}
	primary.Properties["name"] = jsonschema.Definition{Type: jsonschema.Integer}
	schema.Properties["primary"] = primary

	if got := schema.Properties["secondary"].Properties["name"].Type; got != jsonschema.String {
		t.Errorf("secondary.name type = %q after mutating primary, want %q", got, jsonschema.String)
	}
	if got := schema.Defs["annotatedColorInfo"].Properties["name"].Type; got != jsonschema.String {
		t.Errorf("defs name type = %q after mutating primary, want %q", got, jsonschema.String)
	}
}

func TestGenerateSchemaForType_EnumAndNullableTagsOnRef(t *testing.T) {
	type tagged struct {
		Shade annotatedColorInfo `json:"shade" enum:"light,dark" nullable:"true"`
	}
	schema, err := jsonschema.GenerateSchemaForType(tagged{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	shade := schema.Properties["shade"]
	if shade.Ref != "" {
		t.Errorf("expected the referenced definition to be inlined, got $ref %q", shade.Ref)
	}
	if len(shade.Enum) != 2 || shade.Enum[0] != "light" || shade.Enum[1] != "dark" {
		t.Errorf("enum = %v, want [light dark]", shade.Enum)
	}
	if !shade.Nullable {
		t.Error("nullable = false, want true")
	}

	assertNoRefSiblings(t, schema)
}

func TestGenerateSchemaForType_AnnotatedRefOnNamedRoot(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(struct {
		Primary annotatedColorInfo `json:"primary" description:"The primary color"`
	}{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := schema.Properties["primary"].Description; got != "The primary color" {
		t.Errorf("description = %q, want %q", got, "The primary color")
	}
	assertNoRefSiblings(t, schema)
}

type annotatedInner struct {
	Value string `json:"value"`
}

type annotatedOuter struct {
	Inner  annotatedInner `json:"inner" description:"The inner one"`
	Direct annotatedInner `json:"direct"`
}

func TestGenerateSchemaForType_NestedAnnotatedRefs(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(annotatedOuter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	inner := schema.Properties["inner"]
	if inner.Description != "The inner one" || inner.Ref != "" {
		t.Errorf("inner: unexpected schema %+v", inner)
	}
	if got := schema.Properties["direct"].Ref; got != "#/$defs/annotatedInner" {
		t.Errorf("direct: $ref = %q, want %q", got, "#/$defs/annotatedInner")
	}

	// An annotated reference to a type that itself contains annotated
	// references must be resolved in the inlined copy as well.
	type root struct {
		Outer annotatedOuter `json:"outer" description:"The outer one"`
	}
	nested, err := jsonschema.GenerateSchemaForType(root{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	outer := nested.Properties["outer"]
	if outer.Description != "The outer one" || outer.Ref != "" {
		t.Errorf("outer: unexpected schema %+v", outer)
	}
	if got := outer.Properties["inner"].Description; got != "The inner one" {
		t.Errorf("outer.inner: description = %q, want %q", got, "The inner one")
	}
	if got := outer.Properties["inner"].Ref; got != "" {
		t.Errorf("outer.inner: unexpected $ref %q", got)
	}

	assertNoRefSiblings(t, nested)
}

type annotatedNode struct {
	Name  string         `json:"name"`
	Child *annotatedNode `json:"child,omitempty" description:"The child node"`
}

func TestGenerateSchemaForType_AnnotatedSelfRef(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(annotatedNode{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := schema.Defs["annotatedNode"]; !ok {
		t.Fatal("expected defs to contain annotatedNode for self reference")
	}
	child := schema.Properties["child"]
	if child.Description != "The child node" || child.Ref != "" {
		t.Errorf("child: unexpected schema %+v", child)
	}

	assertNoRefSiblings(t, schema)
	if !containsRefString(*schema, "#/$defs/annotatedNode") {
		t.Error("expected the recursion to still be expressed with a $ref")
	}

	data := map[string]any{
		"name":  "root",
		"child": map[string]any{"name": "leaf"},
	}
	if !jsonschema.Validate(*schema, data) {
		t.Error("expected a nested node to validate against the generated schema")
	}
	if jsonschema.Validate(*schema, map[string]any{"name": "root", "child": nil}) {
		t.Error("expected a nil child to fail validation against a non-nullable schema")
	}
}

type annotatedA struct {
	Name string      `json:"name"`
	B    *annotatedB `json:"b,omitempty" description:"The B"`
}

type annotatedB struct {
	A *annotatedA `json:"a,omitempty" description:"The A"`
}

func TestGenerateSchemaForType_AnnotatedMutualRef(t *testing.T) {
	schema, err := jsonschema.GenerateSchemaForType(annotatedA{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, name := range []string{"annotatedA", "annotatedB"} {
		if _, ok := schema.Defs[name]; !ok {
			t.Errorf("expected defs to contain %s", name)
		}
	}
	b := schema.Properties["b"]
	if b.Description != "The B" || b.Ref != "" {
		t.Errorf("b: unexpected schema %+v", b)
	}
	if got := b.Properties["a"].Description; got != "The A" {
		t.Errorf("b.a: description = %q, want %q", got, "The A")
	}

	assertNoRefSiblings(t, schema)

	valid := map[string]any{"name": "a1", "b": map[string]any{"a": map[string]any{"name": "a2"}}}
	if !jsonschema.Validate(*schema, valid) {
		t.Error("expected nested a and b to validate against the generated schema")
	}
	invalid := map[string]any{"name": "a1", "b": map[string]any{"a": map[string]any{"name": 1}}}
	if jsonschema.Validate(*schema, invalid) {
		t.Error("expected a b whose a has a non-string name to fail validation")
	}

	// Definitions are visited in map order, which must not change the result.
	first, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("failed to marshal schema: %v", err)
	}
	for i := 0; i < 20; i++ {
		again, err := jsonschema.GenerateSchemaForType(annotatedA{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		raw, err := json.Marshal(again)
		if err != nil {
			t.Fatalf("failed to marshal schema: %v", err)
		}
		if string(raw) != string(first) {
			t.Fatalf("schema changed between runs:\n%s\n%s", first, raw)
		}
	}
}

type annotatedBranch struct {
	Trunk *annotatedTrunk `json:"trunk"`
}

type annotatedTrunk struct {
	Branch annotatedBranch `json:"branch" description:"The branch"`
}

type annotatedLeaf struct {
	Tree *annotatedTree `json:"tree" description:"Back to the tree"`
}

type annotatedTree struct {
	Leaf annotatedLeaf `json:"leaf"`
}

// TestGenerateSchemaForType_AnnotatedRefWithRootFlattening covers references
// between an annotated field and the root type, which is moved out of $defs.
func TestGenerateSchemaForType_AnnotatedRefWithRootFlattening(t *testing.T) {
	// The root is referenced by the definition inlined into its own property.
	trunk, err := jsonschema.GenerateSchemaForType(annotatedTrunk{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := trunk.Properties["branch"].Description; got != "The branch" {
		t.Errorf("branch: description = %q, want %q", got, "The branch")
	}
	assertNoRefSiblings(t, trunk)

	// The root is referenced by a definition it refers to.
	tree, err := jsonschema.GenerateSchemaForType(annotatedTree{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := tree.Defs["annotatedLeaf"].Properties["tree"].Description; got != "Back to the tree" {
		t.Errorf("tree: description = %q, want %q", got, "Back to the tree")
	}
	assertNoRefSiblings(t, tree)
}

// assertNoRefSiblings fails the test if any object of the marshaled schema
// contains $ref together with other keywords, or if a reference points to a
// definition that is missing from the root $defs.
func assertNoRefSiblings(t *testing.T, schema *jsonschema.Definition) {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("failed to marshal schema: %v", err)
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("failed to unmarshal schema: %v", err)
	}

	var walk func(path string, node any)
	walk = func(path string, node any) {
		switch n := node.(type) {
		case map[string]any:
			if ref, ok := n["$ref"]; ok {
				if len(n) > 1 {
					t.Errorf("%s: $ref has sibling keywords: %v", path, n)
				}
				name := strings.TrimPrefix(fmt.Sprint(ref), "#/$defs/")
				if _, ok := schema.Defs[name]; !ok {
					t.Errorf("%s: $ref %v does not resolve", path, ref)
				}
			}
			for key, child := range n {
				walk(path+"/"+key, child)
			}
		case []any:
			for i, child := range n {
				walk(fmt.Sprintf("%s/%d", path, i), child)
			}
		}
	}
	walk("#", decoded)
}

func containsRefString(def jsonschema.Definition, ref string) bool {
	if def.Ref == ref {
		return true
	}
	for _, sub := range def.Defs {
		if containsRefString(sub, ref) {
			return true
		}
	}
	for _, prop := range def.Properties {
		if containsRefString(prop, ref) {
			return true
		}
	}
	if def.Items != nil && containsRefString(*def.Items, ref) {
		return true
	}
	for _, sub := range def.AnyOf {
		if containsRefString(sub, ref) {
			return true
		}
	}
	return false
}
