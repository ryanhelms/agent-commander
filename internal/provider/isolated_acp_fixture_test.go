package provider

import (
	"context"
	"fmt"
	"os/exec"
	"testing"
	"time"

	agentacp "agent-acp.local/sdks/go"
	model "agent-acp.local/sdks/go/model"
	"agent-acp.local/sdks/go/runtime"
	"agentcommander/internal/service"
)

// runIsolatedACPFixture drives the regular ACP runtime against an actual
// fixture adapter inside the isolated container. It is test-only because
// service launch has not yet acquired an authorized attachment contract.
func runIsolatedACPFixture(t *testing.T, parent context.Context, container, project string, worker service.LaunchSpec, ownerSocket, statePath, unselected string) {
	t.Helper()
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	config := runtime.Config{
		HarnessInstance:  "isolated-fixture",
		Command:          docker,
		Args:             []string{"exec", "-i", "-w", "/workspace", container, "python3", "-u", "/fixture.py"},
		WorkingDirectory: project,
		MCPServers: []runtime.MCPServer{{Name: "commander", Command: "/agentctl", Args: []string{"mcp"}, Env: map[string]string{
			"AGENT_COMMANDER_HOME": "/tmp/gateway", "AGENT_COMMANDER_SOCKET": "/tmp/gateway/api.sock",
			"AGENT_COMMANDER_WORKER_ID": worker.ID, "AGENT_COMMANDER_RUN_ID": worker.RunID,
			"AGENT_COMMANDER_TOKEN": worker.Token, "AGENT_COMMANDER_ROLE": worker.Role,
			"FIXTURE_OWNER_SOCKET": ownerSocket, "FIXTURE_STATE": statePath, "FIXTURE_UNSELECTED": unselected,
		}}},
	}
	rt, err := runtime.New(config)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	client := agentacp.New(rt)
	opened, err := client.Open(ctx, &model.OpenRequest{HarnessInstance: config.HarnessInstance, WorkingDirectory: "/workspace"})
	if err != nil {
		t.Fatalf("open isolated ACP fixture: %v", err)
	}
	if opened.GetSession().GetRef().GetSessionId() != "isolated-acp-fixture" {
		t.Fatalf("unexpected fixture session: %v", opened.GetSession())
	}
	ref := opened.GetSession().GetRef()
	done := make(chan error, 1)
	go func() {
		verified := false
		for observation, err := range client.Observe(ctx, &model.ObserveRequest{Session: ref}) {
			if err != nil {
				done <- err
				return
			}
			if observation.GetText().GetText() == "ISOLATED_FIXTURE_VERIFIED" {
				verified = true
			}
			if ended := observation.GetTurnEnded(); ended != nil {
				if !verified || ended.GetReason() != "end_turn" {
					done <- fmt.Errorf("fixture turn ended %q without verified evidence", ended.GetReason())
					return
				}
				done <- nil
				return
			}
		}
		done <- fmt.Errorf("fixture observation ended before verification")
	}()
	_, err = client.Send(ctx, &model.SendRequest{Session: ref, OperationId: "isolated-fixture-check", Text: "verify isolated attachment"})
	if err != nil {
		t.Fatalf("send isolated fixture task: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("isolated fixture evidence: %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("wait for isolated fixture: %v", ctx.Err())
	}
}
