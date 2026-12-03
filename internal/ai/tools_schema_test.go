package ai

import "testing"

func TestToolSchemaSingleSource(t *testing.T) {
	all, err := loadToolSchemas()
	if err != nil {
		t.Fatalf("load schemas: %v", err)
	}
	tools := BuildTools(testAgent(t.TempDir()), nil)
	for name, tool := range tools {
		e, ok := all[name]
		if !ok {
			t.Fatalf("tool %s has no schema", name)
		}
		if tool.Description != e.Description {
			t.Fatalf("tool %s description drift", name)
		}
		if tool.Parameters == nil {
			t.Fatalf("tool %s parameters nil", name)
		}
	}
	for name := range all {
		if tools[name] == nil {
			t.Fatalf("schema %s has no tool", name)
		}
	}
}
