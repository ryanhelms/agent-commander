package service

import (
	"context"
	"net/http"

	"agentcommander/internal/worktrees"
)

type launchCheckKey struct{}

type launchPrerequisites struct {
	client, path, host, kind   string
	agent                      bool
	projectOnly, chatReplyOnly bool
}

type launchPreparation struct {
	input                launchPrerequisites
	id, checkout, branch string
	projectPath          string
	source, isolated     *worktrees.Checkout
	err                  error
	harnessGate          func() (string, error)
	defaultModel         string
	legacy               *legacySessionProof
	legacySpec           LaunchSpec
}

type launchCheck struct {
	prepare func(context.Context) launchPreparation
}

func (*launchCheck) Error() string { return "launch prerequisites need verification" }

func (check *launchCheck) prepareRequest(r *http.Request) (*http.Request, error) {
	ctx := r.Context()
	prepared := check.prepare(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.WithContext(context.WithValue(ctx, launchCheckKey{}, prepared)), nil
}

func (s *service) prepareLaunch(ctx context.Context, input launchPrerequisites) (launchPreparation, error) {
	if prepared, ok := ctx.Value(launchCheckKey{}).(launchPreparation); ok {
		if prepared.input != input {
			return launchPreparation{}, conflict("launch changed during verification")
		}
		if prepared.harnessGate != nil {
			model, err := prepared.harnessGate()
			if err != nil {
				return launchPreparation{}, err
			}
			if !input.chatReplyOnly {
				prepared.defaultModel = model
			}
		}
		return prepared, prepared.err
	}
	return launchPreparation{}, &launchCheck{prepare: func(ctx context.Context) launchPreparation {
		prepared := launchPreparation{input: input, id: randomID("w-"), checkout: input.path}
		prepared.err = s.checkLaunch(ctx, &prepared)
		return prepared
	}}
}

func (s *service) checkLaunch(ctx context.Context, prepared *launchPreparation) error {
	input := prepared.input
	if input.host == "" {
		path, err := existingProjectDirectory(input.path)
		if err != nil {
			return err
		}
		prepared.projectPath = path
	}
	if input.projectOnly {
		return nil
	}
	if input.host == "" || input.host == "localhost" {
		if input.agent {
			if launcher, ok := s.agentsState().launcher.(interface{ CheckAgentClient(string) error }); ok {
				if err := launcher.CheckAgentClient(input.client); err != nil {
					return conflict(err.Error())
				}
			}
		}
		if err := s.checkFreshClient(prepared); err != nil {
			return conflict(err.Error())
		}
	} else {
		placement, ok := s.agentsState().launcher.(hostPlacement)
		if !ok {
			return conflict("SSH hosts are unavailable")
		}
		checkout, err := placement.WorkerCheckout(input.host, input.path, input.client)
		if err != nil {
			return conflict(err.Error())
		}
		prepared.checkout = checkout
	}
	if input.host == "" {
		prepared.branch = checkoutBranch(ctx, input.path)
	}
	if input.kind != "coding" {
		return nil
	}
	if input.host != "localhost" {
		return conflict("coding worktree placement currently requires the coordinator's host")
	}
	if checker, ok := s.agentsState().launcher.(interface{ CheckCodingClient(string) error }); ok {
		if err := checker.CheckCodingClient(input.client); err != nil {
			return conflict(err.Error())
		}
	}
	base, err := worktrees.Source(ctx, input.path)
	if err != nil {
		return conflict(err.Error())
	}
	git, err := worktrees.New()
	if err != nil {
		return err
	}
	placement, err := git.Plan(ctx, base, prepared.id)
	if err != nil {
		return conflict(err.Error())
	}
	prepared.source, prepared.isolated, prepared.checkout = &base, &placement, placement.Path
	return nil
}

func (s *service) checkFreshClient(prepared *launchPreparation) error {
	state := s.agentsState()
	input := prepared.input
	if checker, ok := state.launcher.(interface {
		CheckFreshClient(string, bool) (string, error)
	}); ok {
		id, err := checker.CheckFreshClient(input.client, input.chatReplyOnly)
		if id != "" && state.prepareHarnessGate != nil {
			prepared.harnessGate = state.prepareHarnessGate(id)
		}
		return err
	}
	if input.chatReplyOnly {
		if checker, ok := state.launcher.(interface{ CheckChatReplyClient(string) error }); ok {
			return checker.CheckChatReplyClient(input.client)
		}
	}
	if checker, ok := state.launcher.(interface{ CheckClient(string) error }); ok {
		return checker.CheckClient(input.client)
	}
	return nil
}
