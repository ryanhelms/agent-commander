APP = dist/Agent Commander.app
MACOS = $(APP)/Contents/MacOS
RESOURCES = $(APP)/Contents/Resources
SWIFT_RESOURCES = AgentCommander_AgentCommander.bundle
APP_INPUTS ?= dist
CONFIG ?= debug
CODE_SIGN_IDENTITY ?= -

# A local signing choice follows this repository's linked worktrees.
empty :=
space := $(empty) $(empty)
GIT_COMMON_DIR := $(shell git rev-parse --path-format=absolute --git-common-dir)
ifneq ($(strip $(GIT_COMMON_DIR)),)
-include $(subst $(space),\ ,$(GIT_COMMON_DIR)/agent-commander-signing.mk)
endif
NETWORK_CODE_SIGN_IDENTITY ?= $(CODE_SIGN_IDENTITY)
NETWORK_CODE_SIGN_KEYCHAIN ?=
NATIVE_TEST_JOBS ?= 3

PG_FORMULA ?= postgresql@17
# Resolves the agent-acp SDK checkouts from any checkout or worktree.
SDK_GOWORK := $(shell sh packaging/sdk-workspace.sh)

.PHONY: app cli network network-package relay postgres sdk-paths pilot-macos test test-contracts test-native test-native-ci test-native-focus test-multiplayer-docker smoke run reload dev generate \
	qa-native qa-native-build qa-native-status qa-native-stop qa-native-refresh

define build-app-ui
	swift build -c $(CONFIG) --product AgentCommander
	mkdir -p "$(MACOS)" "$(RESOURCES)"
	bin_path="$$(swift build -c $(CONFIG) --show-bin-path)" && \
		cp "$$bin_path/AgentCommander" "$(MACOS)/AgentCommander" && \
		ditto "$$bin_path/$(SWIFT_RESOURCES)" "$(RESOURCES)/$(SWIFT_RESOURCES)" && \
		ditto "$$bin_path/SwiftTerm_SwiftTerm.bundle" "$(RESOURCES)/SwiftTerm_SwiftTerm.bundle"
endef

define sign-app
	cp packaging/Info.plist "$(APP)/Contents/Info.plist"
	sh packaging/stamp-version.sh "$(APP)/Contents/Info.plist"
	if [ -n "$(APP_QA_ID)" ]; then \
		plutil -replace CFBundleName -string 'Agent Commander QA' "$(APP)/Contents/Info.plist" && \
		plutil -replace CFBundleDisplayName -string 'Agent Commander QA' "$(APP)/Contents/Info.plist" && \
		plutil -replace CFBundleIdentifier -string "$(APP_QA_ID)" "$(APP)/Contents/Info.plist" && \
		plutil -remove CFBundleURLTypes "$(APP)/Contents/Info.plist" && \
		plutil -insert AgentCommanderQAHelperKey -string "$(APP_QA_HELPER_KEY)" "$(APP)/Contents/Info.plist" && \
		plutil -insert AgentCommanderQAHelperRevision -string "$(APP_QA_HELPER_REVISION)" "$(APP)/Contents/Info.plist"; \
	fi
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" "$(APP)"
endef

app: cli network-package relay postgres
	$(build-app-ui)
	cp "$(APP_INPUTS)/agentctl" "$(MACOS)/agentctl"
	cp "$(APP_INPUTS)/commander-network" "$(MACOS)/commander-network"
	cp "$(APP_INPUTS)/commander-relay" "$(MACOS)/commander-relay"
	rm -rf "$(RESOURCES)/postgres" && ditto "$(APP_INPUTS)/postgres" "$(RESOURCES)/postgres"
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" "$(MACOS)/agentctl"
	codesign --force --sign "$(CODE_SIGN_IDENTITY)" "$(MACOS)/commander-relay"
	$(sign-app)

# Used by native-qa.py only after verifying its private staged bundle and helper inputs.
qa-native-refresh:
	@test -n "$(APP_QA_ID)" && test -x "$(MACOS)/agentctl"
	$(build-app-ui)
	$(sign-app)

qa-native qa-native-build: export QA_MAKE = $(MAKE)
qa-native qa-native-build: export QA_SDK_GOWORK = $(SDK_GOWORK)
qa-native qa-native-build: export QA_CONFIG = $(CONFIG)
qa-native qa-native-build: export QA_SIGN_IDENTITY = $(CODE_SIGN_IDENTITY)
qa-native qa-native-build: export QA_NETWORK_SIGN_IDENTITY = $(NETWORK_CODE_SIGN_IDENTITY)
qa-native qa-native-build: export QA_NETWORK_SIGN_KEYCHAIN = $(NETWORK_CODE_SIGN_KEYCHAIN)
qa-native qa-native-build: export QA_SDK_RELEASE = $(SDK_RELEASE)
qa-native qa-native-build: export QA_PG_FORMULA = $(PG_FORMULA)

qa-native qa-native-build qa-native-status qa-native-stop:
	@python3 -I packaging/native-qa.py "$@"

pilot-macos:
	python3 packaging/macos-pilot.py --sign "$(CODE_SIGN_IDENTITY)" --sdk-release "$(SDK_RELEASE)" --notary-profile "$(PILOT_NOTARY_PROFILE)"

network:
	mkdir -p "$(APP_INPUTS)"
	cd multiplayer && go build -o "$(abspath $(APP_INPUTS))/commander-network" ./cmd/commander-network

# Keychain can pin this helper to its code hash. Omit checkout-specific build data.
network-package:
	mkdir -p "$(APP_INPUTS)"
	cd multiplayer && go build -trimpath -buildvcs=false -o "$(abspath $(APP_INPUTS))/commander-network" ./cmd/commander-network
	codesign --force --identifier local.agentcommander.network --sign "$(NETWORK_CODE_SIGN_IDENTITY)" \
		$(if $(strip $(NETWORK_CODE_SIGN_KEYCHAIN)),--keychain "$(NETWORK_CODE_SIGN_KEYCHAIN)") "$(APP_INPUTS)/commander-network"

relay:
	mkdir -p "$(APP_INPUTS)"
	cd multiplayer && go build -o "$(abspath $(APP_INPUTS))/commander-relay" ./cmd/commander-relay

# The host-mode relay's database: a relocated copy of Homebrew PostgreSQL.
postgres: $(APP_INPUTS)/postgres/bin/postgres

$(APP_INPUTS)/postgres/bin/postgres:
	python3 -I packaging/bundle-postgres.py "$(abspath $(APP_INPUTS))/postgres" --formula $(PG_FORMULA)

sdk-paths:
	@echo 'export GOWORK="$(SDK_GOWORK)"'

cli:
	mkdir -p "$(APP_INPUTS)"
ifneq ($(strip $(SDK_RELEASE)),)
	python3 packaging/go-with-sdk.py --release "$(SDK_RELEASE)" build -o "$(APP_INPUTS)/agentctl" ./cmd/agentctl
else ifeq ($(CONFIG),release)
	python3 packaging/go-with-sdk.py build -o "$(APP_INPUTS)/agentctl" ./cmd/agentctl
else
	GOWORK="$(SDK_GOWORK)" go build -o "$(APP_INPUTS)/agentctl" ./cmd/agentctl
endif

# Writes the plugin contract's Go and Swift types from plugin-api/*.schema.json,
# refreshes plugin-api/catalog/mcp-tools.json from the tools mcpbridge registers,
# and writes the Swift tool and tray verb enums from the catalogs.
generate:
	GOWORK="$(SDK_GOWORK)" go run ./plugin-api/gen

test:
	GOWORK="$(SDK_GOWORK)" go test ./...
	cd multiplayer && go test ./...

test-contracts:
	GOWORK="$(SDK_GOWORK)" go test -count=1 ./plugin-api ./plugin-api/gen
	@set -e; names="$$(GOWORK="$(SDK_GOWORK)" go test -list '^TestDelegationOperationMatchesManagedMCPSchema$$' ./internal/service)"; \
		printf '%s\n' "$$names" | grep -F -x -q 'TestDelegationOperationMatchesManagedMCPSchema'
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestDelegationOperationMatchesManagedMCPSchema$$' ./internal/service
	@set -e; for name in TestDelegationOperationHasRegisteredRoute TestDelegationDescriptorMatchesWorkerReceipt; do \
		names="$$(GOWORK="$(SDK_GOWORK)" go test -list "^$$name$$" ./internal/service)"; \
		printf '%s\n' "$$names" | grep -F -x -q "$$name"; done
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestDelegation(OperationHasRegisteredRoute|DescriptorMatchesWorkerReceipt)$$' ./internal/service
	@set -e; for name in TestVerifiedOperationBindingUsesRegisteredHandler TestOperationBindingsRejectIncompatibleRegistrations TestThirdPartyOperationIsMetadataOnly TestOperationBindingsRejectThirdPartySpoof TestThirdPartyUnsupportedBindingDoesNotDegradePlugin; do \
		names="$$(GOWORK="$(SDK_GOWORK)" go test -list "^$$name$$" ./internal/service)"; \
		printf '%s\n' "$$names" | grep -F -x -q "$$name"; done
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^Test(VerifiedOperationBindingUsesRegisteredHandler|OperationBindingsRejectIncompatibleRegistrations|ThirdPartyOperationIsMetadataOnly|OperationBindingsRejectThirdPartySpoof|ThirdPartyUnsupportedBindingDoesNotDegradePlugin)$$' ./internal/service
	@set -e; names="$$(GOWORK="$(SDK_GOWORK)" go test -list '^TestDelegateRegisteredToolForwardsAdvertisedOptions$$' ./internal/mcpbridge)"; \
		printf '%s\n' "$$names" | grep -F -x -q 'TestDelegateRegisteredToolForwardsAdvertisedOptions'
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestDelegateRegisteredToolForwardsAdvertisedOptions$$' ./internal/mcpbridge
	@set -e; names="$$(GOWORK="$(SDK_GOWORK)" go test -list '^TestToolDescriptorsPreserveAdvertisedOutputSchemas$$' ./internal/mcpbridge)"; \
		printf '%s\n' "$$names" | grep -F -x -q 'TestToolDescriptorsPreserveAdvertisedOutputSchemas'
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestToolDescriptorsPreserveAdvertisedOutputSchemas$$' ./internal/mcpbridge
	@set -e; names="$$(GOWORK="$(SDK_GOWORK)" go test -list '^TestDelegateCLIImplementsAdvertisedMCPFields$$' ./cmd/agentctl)"; \
		printf '%s\n' "$$names" | grep -F -x -q 'TestDelegateCLIImplementsAdvertisedMCPFields'
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestDelegateCLIImplementsAdvertisedMCPFields$$' ./cmd/agentctl
	@set -e; names="$$(GOWORK="$(SDK_GOWORK)" go test -list '^TestDelegateRegisteredCommandMapsRoute$$' ./cmd/agentctl)"; \
		printf '%s\n' "$$names" | grep -F -x -q 'TestDelegateRegisteredCommandMapsRoute'
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestDelegateRegisteredCommandMapsRoute$$' ./cmd/agentctl
	@set -e; for name in TestOperationInventoryMatchesBaseline TestOperationInventoryDetectsRegistrationAndSchemaChanges TestOperationInventoryCanonicalizesSchemaObjects; do \
		names="$$(GOWORK="$(SDK_GOWORK)" go test -list "^$$name$$" ./cmd/agentctl)"; \
		printf '%s\n' "$$names" | grep -F -x -q "$$name"; done
	GOWORK="$(SDK_GOWORK)" go test -count=1 -run '^TestOperationInventory' ./cmd/agentctl

test-multiplayer-docker:
	python3 multiplayer/deploy/rehearsal/acceptance.py

# Hosted CI runs deadline-sensitive and WebKit integration suites in a separate process.
test-native-focus: export COMMANDER_TEST_FILTER = $(FILTER)
test-native test-native-ci test-native-focus:
	@set -eu; \
	if [ "$@" = test-native-focus ] && [ -z "$${COMMANDER_TEST_FILTER:-}" ]; then \
		echo 'Usage: make test-native-focus FILTER=CommanderHostsTests' >&2; exit 2; \
	fi; \
	dev="$${DEVELOPER_DIR:-$$(xcode-select -p)}"; \
	frameworks="$$dev/Library/Developer/Frameworks"; \
	set -- --enable-swift-testing --disable-xctest --jobs "$(NATIVE_TEST_JOBS)"; \
	if [ -d "$$frameworks/Testing.framework" ]; then \
		set -- "$$@" -Xswiftc "-F$$frameworks" \
			-Xswiftc -plugin-path -Xswiftc "$$dev/usr/lib/swift/host/plugins/testing" \
			-Xlinker "-F$$frameworks" -Xlinker -rpath -Xlinker "$$frameworks" \
			-Xlinker -rpath -Xlinker "$$dev/Library/Developer/usr/lib"; \
	fi; \
	if [ "$@" = test-native-ci ]; then \
		isolated_suites='AdapterUpdateFeedTests|AgentsWindowSessionTests|CommanderHostsTests|MultiplayerLiveModelTests|NeedsYouReviewFocusTests|WebPanelHostTests'; \
		swift test "$$@" --skip "$$isolated_suites"; \
		exec swift test "$$@" --skip-build --no-parallel --filter "$$isolated_suites"; \
	fi; \
	if [ "$@" = test-native-focus ]; then \
		result=$$(mktemp "$${TMPDIR:-/tmp}/commander-focus.XXXXXX"); \
		trap 'rm -f "$$result"' EXIT; \
		swift test "$$@" --no-parallel --filter "$$COMMANDER_TEST_FILTER" --xunit-output "$$result"; \
		python3 -I -c 'import sys, xml.etree.ElementTree as ET; from pathlib import Path; raw = Path(sys.argv[1]).read_bytes(); done = raw.strip() and any(case.find("skipped") is None for case in ET.fromstring(raw).iter("testcase")); sys.exit(0 if done else "The filter did not run any native tests.")' "$$result"; \
		exit 0; \
	fi; \
	exec swift test "$$@"

smoke:
	AGENT_COMMANDER_TEST_INTEGRATION=1 AGENT_COMMANDER_TEST_TMUX=1 go test -count=1 ./cmd/agentctl ./internal/provider

run:
	@if [ ! -x "$(MACOS)/AgentCommander" ] || [ ! -f "$(APP)/Contents/Info.plist" ]; then $(MAKE) app; fi
	open "$(APP)"

# Hot reload: build, quit the running app, relaunch the new build. RELAY=1 also restarts the relay;
# SERVICE=1 also restarts the local agentctl service.
reload:
	MAKE="$(MAKE)" CONFIG="$(CONFIG)" bash packaging/dev-reload.sh reload $(if $(filter 1,$(RELAY)),--relay) $(if $(filter 1,$(SERVICE)),--service)

# Rebuilds and relaunches on every source change until Ctrl-C. Relay and service changes restart them.
dev:
	MAKE="$(MAKE)" CONFIG="$(CONFIG)" bash packaging/dev-reload.sh watch
