package workspacepolicy

import (
	"errors"
	"reflect"
	"regexp"
	"slices"
)

var (
	ErrLegacyAssociationInvalid  = errors.New("legacy workspace or project identity is invalid")
	ErrLegacyAssociationConflict = errors.New("existing protected policy differs from the legacy association import")
	legacyAssociationID          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
)

// LegacyPersonalProjects is a service-resolved set of existing owner-local
// project IDs. Names, paths, permissions, caller-supplied workspace selectors,
// and source-controlled metadata do not belong in this migration input.
type LegacyPersonalProjects struct {
	WorkspaceID string
	ProjectIDs  []string
}

// ImportLegacyPersonalProjects explicitly initializes protected policy with a
// single personal workspace and its legacy projects, without granting any
// principal, operation, repository, or worker authority. The caller must
// authenticate and authorize the owner and resolve IDs from trusted service
// state. This function does not read, modify, or delete any legacy files.
//
// An identical revision-1 retry succeeds without rewriting policy. Any
// different or advanced policy is preserved and returns a conflict. A failed
// or uncertain store write is returned unchanged and must be recovered under
// the instance store's transaction protocol before retrying. Successful
// import alone does not authorize an operation or complete service cutover.
func ImportLegacyPersonalProjects(policy *Persisted, input LegacyPersonalProjects) error {
	expected, err := legacyPersonalSnapshot(input)
	if err != nil {
		return err
	}
	if policy == nil {
		return errors.New("protected workspace policy is required")
	}
	if err := policy.Initialize(expected); err == nil {
		return nil
	} else if !errors.Is(err, ErrPolicyAlreadyInitialized) {
		return err
	}
	current, err := policy.Load()
	if err != nil {
		return err
	}
	if !sameLegacyPersonalSnapshot(current, expected) {
		return ErrLegacyAssociationConflict
	}
	return nil
}

func legacyPersonalSnapshot(input LegacyPersonalProjects) (Snapshot, error) {
	if !legacyAssociationID.MatchString(input.WorkspaceID) {
		return Snapshot{}, ErrLegacyAssociationInvalid
	}
	ids := slices.Clone(input.ProjectIDs)
	slices.Sort(ids)
	projects := make([]ProjectPolicy, 0, len(ids))
	for i, id := range ids {
		if !legacyAssociationID.MatchString(id) || i > 0 && ids[i-1] == id {
			return Snapshot{}, ErrLegacyAssociationInvalid
		}
		projects = append(projects, ProjectPolicy{ID: id, WorkspaceID: input.WorkspaceID, Members: []ProjectMember{}})
	}
	return Snapshot{
		Revision:    1,
		Principals:  []Principal{},
		Workspaces:  []WorkspacePolicy{{ID: input.WorkspaceID, Grants: []Grant{}}},
		Projects:    projects,
		Attachments: []RepositoryAttachment{},
		Operations:  []Operation{},
	}, nil
}

// The persistence layer owns these bindings; an import retry compares every
// policy field while ignoring only service-selected instance and epoch values.
func sameLegacyPersonalSnapshot(current, expected Snapshot) bool {
	current.InstanceID, current.PolicyEpoch = "", ""
	expected.InstanceID, expected.PolicyEpoch = "", ""
	return reflect.DeepEqual(current, expected)
}
