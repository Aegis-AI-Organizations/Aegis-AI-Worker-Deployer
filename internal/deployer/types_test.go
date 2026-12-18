package deployer

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRegistryAuthMarshalJSONRedactsPassword(t *testing.T) {
	data, err := json.Marshal(RegistryAuth{Host: "registry.example.com", Username: "bot", Password: "hunter2"})
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}
	if strings.Contains(string(data), "hunter2") {
		t.Fatalf("marshaled RegistryAuth leaked the password: %s", data)
	}
	if !strings.Contains(string(data), "[REDACTED]") {
		t.Fatalf("expected redacted marker, got: %s", data)
	}
}

func TestTopologyWorkloadUnmarshalsRegistry(t *testing.T) {
	var workload TopologyWorkload
	err := json.Unmarshal([]byte(`{
		"name": "api",
		"image": "registry.example.com/org/api:1.0",
		"registry": {"host": "registry.example.com", "username": "bot", "password": "hunter2"}
	}`), &workload)
	if err != nil {
		t.Fatalf("Unmarshal returned error: %v", err)
	}
	if workload.Registry == nil {
		t.Fatalf("expected Registry to be populated")
	}
	if workload.Registry.Host != "registry.example.com" || workload.Registry.Username != "bot" || workload.Registry.Password != "hunter2" {
		t.Fatalf("unexpected registry: %+v", workload.Registry)
	}
}

func TestTopologyMarshalIndentNeverLeaksRegistryPassword(t *testing.T) {
	topology := SandboxTopology{Workloads: []TopologyWorkload{{
		Name:     "api",
		Image:    "registry.example.com/org/api:1.0",
		Registry: &RegistryAuth{Host: "registry.example.com", Username: "bot", Password: "hunter2"},
	}}}
	data, err := json.MarshalIndent(topology, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent returned error: %v", err)
	}
	if strings.Contains(string(data), "hunter2") {
		t.Fatalf("topology JSON leaked the registry password: %s", data)
	}
}

func TestRegistryAuthMarshalJSONKeepsRefVisible(t *testing.T) {
	data, err := json.Marshal(RegistryAuth{Host: "registry.example.com", Ref: "scan-123"})
	if err != nil {
		t.Fatalf("Marshal returned error: %v", err)
	}
	if !strings.Contains(string(data), `"ref":"scan-123"`) {
		t.Fatalf("expected ref to be visible, got: %s", data)
	}
}
