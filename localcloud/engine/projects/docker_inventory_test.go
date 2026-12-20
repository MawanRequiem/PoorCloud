package projects

import "testing"

func TestDockerInventoryIdentityAndLocalEndpoint(t *testing.T) {
	for _, value := range []string{"tcp://127.0.0.1:2375", "ssh://user@host", "unix://relative"} {
		if localDockerEndpoint(value) {
			t.Fatalf("unsafe endpoint %s", value)
		}
	}
	for _, value := range []string{"unix:///var/run/docker.sock", "npipe:////./pipe/docker_engine"} {
		if !localDockerEndpoint(value) {
			t.Fatalf("local endpoint rejected %s", value)
		}
	}
	if _, err := decodeDockerInventory([]byte(`{"ID":"abc","Names":"db"}` + "\n" + `{"ID":"def","Names":"cache"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeDockerInventory([]byte(`{"Names":"db"}`)); err == nil {
		t.Fatal("missing object identity accepted")
	}
}
