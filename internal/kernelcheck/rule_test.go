package kernelcheck

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The cases below are the matching rule's documentation: each one says what
// counts as a kernel file naming a feature and what does not.

func ownersFor(m map[string]string) func(string) string {
	return func(f string) string { return m[f] }
}

func refSet(refs []ref) []string {
	var out []string
	for _, r := range refs {
		out = append(out, r.file+" "+r.symbol+" "+r.feature)
	}
	sort.Strings(out)
	return out
}

func TestGoRuleResolvesIdentifiersNotWords(t *testing.T) {
	sources := map[string][]byte{
		"internal/x/feature.go": []byte(`package x

type Board struct{ Name string }

func (s *Server) handleBoard() {}

func ListBoards() []Board { return nil }

var Limit = 3
`),
		"internal/x/kernel.go": []byte(`package x

import (
	"strings"

	"agentcommander/internal/y"
)

// Board, ListBoards and handleBoard in a comment do not count.
type Server struct{ Name string }

func (s *Server) routes() {
	_ = "Board ListBoards Limit"  // a string does not count
	f := s.handleBoard            // a method value counts as Server.handleBoard
	_ = f
	Limit := 1                    // a local that shadows a feature name does not count
	_ = Limit
	_ = Server{Name: "x"}         // a composite-literal key is a field and does not count
	_ = y.Deploy                  // a selector into a feature package counts
	_ = y.Shared                  // a selector into the package's kernel file does not
	_ = ListBoards()              // a package-level feature function counts
	_ = strings.ToUpper("Board")  // imports from outside the module never count
}
`),
		"internal/y/deploy.go": []byte(`package y

func Deploy() {}
`),
		"internal/y/shared.go": []byte(`package y

func Shared() {}
`),
		"internal/z/z.go": []byte(`package z

import _ "agentcommander/internal/y"
`),
	}
	owner := ownersFor(map[string]string{
		"internal/x/feature.go": "teams", "internal/x/kernel.go": ownerKernel,
		"internal/y/deploy.go": "hosts", "internal/y/shared.go": ownerKernel,
		"internal/z/z.go": ownerKernel,
	})
	refs, err := scanGo(sources, owner)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/x/kernel.go ListBoards teams",
		"internal/x/kernel.go Server.handleBoard teams",
		"internal/x/kernel.go y.Deploy hosts",
		`internal/z/z.go import _ "agentcommander/internal/y" hosts`,
	}
	if got := refSet(refs); !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %q\nwant %q", got, want)
	}
}

func TestSwiftRuleReadsCodeAndModuleTypes(t *testing.T) {
	sources := map[string][]byte{
		"Sources/App/Inbox.swift": []byte(`import SwiftUI

struct NeedsYouItem {}
private struct Row {}
fileprivate enum Hidden {}
@MainActor
final class InboxModel {}
@MainActor final class InboxStore {}
    struct Nested {}
func inboxHelper() {}
extension CockpitModel { struct Extra {} }
`),
		"Sources/App/Kernel.swift": []byte(`import SwiftUI

// NeedsYouItem in a comment does not count.
/* outer /* NeedsYouItem nested */ InboxModel still a comment */
let a = "NeedsYouItem \(InboxModel.self) done"   // strings and their interpolation are blanked
let b = #"InboxModel "quoted" NeedsYouItem"#
let c = """
    NeedsYouItem InboxModel
    """
struct Row {}                        // the feature's Row is private, so not a feature symbol
let d = cockpit.NeedsYouItem         // after a dot: a member, not the module's type
let n = Nested()                     // Nested is not top-level in the feature file
let h = inboxHelper()                // top-level functions are not feature symbols
var e: [NeedsYouItem] = []           // counts
extension InboxStore {}              // counts
`),
		"Sources/App/Shadow.swift": []byte(`struct Holder {
    enum NeedsYouItem { case one }   // the kernel file declares the name itself
    let item: NeedsYouItem = .one
}
`),
	}
	owner := ownersFor(map[string]string{
		"Sources/App/Inbox.swift": "needs-you", "Sources/App/Kernel.swift": ownerKernel,
		"Sources/App/Shadow.swift": ownerKernel,
	})
	want := []string{
		"Sources/App/Kernel.swift InboxStore needs-you",
		"Sources/App/Kernel.swift NeedsYouItem needs-you",
	}
	if got := refSet(scanSwift(sources, owner)); !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %q\nwant %q", got, want)
	}
}

func TestKernelBoundaryRejectsMatchingException(t *testing.T) {
	swift := map[string][]byte{
		"Sources/App/Inbox.swift":  []byte("struct InboxItem {}\n"),
		"Sources/App/Kernel.swift": []byte("let item = InboxItem()\n"),
	}
	swiftRefs := scanSwift(swift, ownersFor(map[string]string{
		"Sources/App/Inbox.swift": "needs-you", "Sources/App/Kernel.swift": ownerKernel,
	}))
	golang := map[string][]byte{
		"internal/x/teams.go":  []byte("package x\n\ntype TeamBoard struct{}\n"),
		"internal/x/kernel.go": []byte("package x\n\nvar _ = TeamBoard{}\n"),
	}
	goRefs, err := scanGo(golang, ownersFor(map[string]string{
		"internal/x/teams.go": "teams", "internal/x/kernel.go": ownerKernel,
	}))
	if err != nil {
		t.Fatal(err)
	}

	for _, lane := range []struct {
		name, allowFile, ownerFile, section, kernelFile, symbol, finding string
		refs                                                             []ref
	}{
		{"swift", appAllowFile, appOwnersFile, "[5.4] Needs you, app half",
			"Sources/App/Kernel.swift", "InboxItem", "Sources/App/Kernel.swift names InboxItem (needs-you, item 5.4)", swiftRefs},
		{"go", serviceAllowFile, serviceOwnersFile, "[5.10] Teams, service half",
			"internal/x/kernel.go", "TeamBoard", "internal/x/kernel.go names TeamBoard (teams, item 5.10)", goRefs},
	} {
		t.Run(lane.name, func(t *testing.T) {
			if len(lane.refs) != 1 {
				t.Fatalf("expected one real scanner finding, got %v", lane.refs)
			}
			allowPath := filepath.Join(t.TempDir(), lane.allowFile)
			empty := "# Closed after Phase 5.\n" + lane.section + ": 0 entries in 0 files\n"
			matching := lane.section + ": 1 entries in 1 files\n" + lane.kernelFile + "\n    " + lane.symbol + "\n"

			for _, test := range []struct {
				name, content   string
				refs            []ref
				allow, reported bool
			}{
				{"clean boundary", empty, nil, false, false},
				{"listed exception only", matching, nil, true, false},
				{"reference only", empty, lane.refs, false, true},
				{"matched legacy exception", matching, lane.refs, true, true},
			} {
				t.Run(test.name, func(t *testing.T) {
					if err := os.WriteFile(allowPath, []byte(test.content), 0o644); err != nil {
						t.Fatal(err)
					}
					for _, prune := range []string{"", "1"} {
						t.Setenv("KERNELCHECK_PRUNE", prune)
						err := checkKernelBoundary(allowPath, lane.ownerFile, test.refs)
						if !test.allow && !test.reported {
							if err != nil {
								t.Fatalf("clean boundary failed: %v", err)
							}
						} else if err == nil ||
							strings.Contains(err.Error(), "the Phase 5 allow-list must remain empty") != test.allow ||
							strings.Contains(err.Error(), lane.finding) != test.reported {
							t.Fatalf("KERNELCHECK_PRUNE=%q: expected allow-list violation=%t and reference violation=%t, got %v",
								prune, test.allow, test.reported, err)
						}
						if got, err := os.ReadFile(allowPath); err != nil || string(got) != test.content {
							t.Fatalf("KERNELCHECK_PRUNE=%q changed the allow-list: %q (%v)", prune, got, err)
						}
					}
				})
			}
		})
	}
}

func TestGeneratedSwiftUsesServiceOwnerMap(t *testing.T) {
	rules := map[string][]*ownerRule{
		appOwnersFile: {
			{pattern: "Sources/AgentCommander/PluginPage.swift", owner: ownerKernel},
			{pattern: "Sources/AgentCommander/Plugin*.swift", owner: "plugins"},
		},
		serviceOwnersFile: {
			{pattern: "Sources/AgentCommander/*.generated.swift", owner: ownerExempt},
			{pattern: "internal/service/*.go", owner: ownerKernel},
		},
	}
	for file, want := range map[string]string{
		"Sources/AgentCommander/PluginContract.generated.swift":  ownerExempt,
		"Sources/AgentCommander/ContractCatalog.generated.swift": ownerExempt,
		"Sources/AgentCommander/PluginPage.swift":                ownerKernel,
		"Sources/AgentCommander/PluginInspector.swift":           "plugins",
		"internal/service/api.go":                                ownerKernel,
	} {
		if got := ownerOf(rules[ownerMap(file)], file); got != want {
			t.Errorf("owner of %s = %q, want %q", file, got, want)
		}
	}
}

func TestItemsFollowFeatureSideAndClient(t *testing.T) {
	cases := []struct{ file, feature, want string }{
		{"Sources/AgentCommander/CockpitView.swift", "agents", "5.2"},
		{"internal/service/api.go", "agents", "5.3"},
		{"Sources/AgentCommander/ServiceClient.swift", "teams", "5.16"},
		{"cmd/agentctl/main.go", "hosts", "5.15"},
		{"cmd/agentctl/main.go", "linear", "5.14"},
		{"internal/service/api.go", "harnesses", "harnesses"},
		{"Sources/AgentCommander/CockpitView.swift", "mqtt", "3.14"},
	}
	for _, c := range cases {
		if got := itemFor(c.file, c.feature); got != c.want {
			t.Errorf("itemFor(%s, %s) = %s, want %s", c.file, c.feature, got, c.want)
		}
	}
	for f := range features {
		if _, ok := featureItems[f]; !ok {
			t.Errorf("feature %s has no item", f)
		}
	}
}

func TestSwiftRuleCountsMembersFeatureFilesAddWithExtension(t *testing.T) {
	sources := map[string][]byte{
		"Sources/App/Teams.swift": []byte(`import Foundation

extension ServiceClient {
    func teamsBoard() async throws -> Data { Data() }
    static let teamsLimit = 3
    private func teamsSecret() {}
    func reload() {}
    struct TeamsRow {}
    func roster() {}
    func roster(id: String) {}
}

@MainActor extension CockpitModel {
    var teamsOpen: Bool { true }
    func shared() {}
}

private extension ServiceClient {
    func teamsHidden() {}
}

extension ServiceClient { func teamsInline() {} }
`),
		"Sources/App/Client.swift": []byte(`import Foundation

final class ServiceClient {
    func reload() {}                          // a kernel member of the same name: the word is ambiguous
    func board() async throws {
        _ = try await teamsBoard()            // implicit self inside the extended type counts
    }
}
`),
		"Sources/App/Kernel.swift": []byte(`import Foundation

// teamsInline in a comment does not count.
func open(model: CockpitModel, client: ServiceClient) async throws {
    _ = "\(client.teamsLimit)"               // strings and their interpolation are blanked
    _ = model.teamsOpen                        // after a dot counts
    _ = ServiceClient.teamsLimit               // a static member counts
    _ = client.teamsHidden                     // a private extension's member does not count
    _ = client.teamsSecret                     // a private member does not count
    client.reload()                            // declared in a kernel file too, so not counted
    _ = ServiceClient.TeamsRow()               // a nested type counts as a member
    model.shared()                             // declared again below, so not counted
    client.roster(id: "x")                     // overloads of one member count when called
    _ = Holder().roster                        // without a call it may be Holder's property
    if let r = holder.roster { _ = r }         // a brace is not a call
}

func send(teamsInline: Int) {}               // a bare word outside the type, and a label, do not count

struct Holder { func shared() {}; var roster: Int? = nil }
`),
	}
	owner := ownersFor(map[string]string{
		"Sources/App/Teams.swift": "teams", "Sources/App/Client.swift": ownerKernel,
		"Sources/App/Kernel.swift": ownerKernel,
	})
	want := []string{
		"Sources/App/Client.swift ServiceClient.teamsBoard teams",
		"Sources/App/Kernel.swift CockpitModel.teamsOpen teams",
		"Sources/App/Kernel.swift ServiceClient.TeamsRow teams",
		"Sources/App/Kernel.swift ServiceClient.roster teams",
		"Sources/App/Kernel.swift ServiceClient.teamsLimit teams",
	}
	if got := refSet(scanSwift(sources, owner)); !reflect.DeepEqual(got, want) {
		t.Fatalf("refs\n got %q\nwant %q", got, want)
	}
}
