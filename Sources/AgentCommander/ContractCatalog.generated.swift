// Code generated from plugin-api/catalog/*.json by `make generate`. DO NOT EDIT.

/// One MCP tool Commander registers for a managed session (internal/mcpbridge), in catalog
/// order. Its label, symbol, domain and name parsing are in CommanderToolCatalog.swift; a new
/// tool does not compile until it has them.
enum CommanderTool: String, CaseIterable, Sendable {
    case delegate = "commander_delegate"
    case ask = "commander_ask"
    case wait = "commander_wait"
    case withdrawQuestion = "commander_withdraw_question"
    case reply = "commander_reply"
    case reconcileReply = "commander_reconcile_reply"
    case result = "commander_result"
    case commit = "commander_commit"
    case integrate = "commander_integrate"
    case send = "commander_send"
    case interrupt = "commander_interrupt"
    case stopWorker = "commander_stop_worker"
    case status = "commander_status"
    /// Coordinator only.
    case listTools = "commander_list_tools"
    /// Coordinator only.
    case callTool = "commander_call_tool"
    /// Coordinator only.
    case networkInbox = "commander_network_inbox"
    /// Coordinator only.
    case networkDiscover = "commander_network_discover"
    /// Coordinator only.
    case networkSubmit = "commander_network_submit"
    /// Coordinator only.
    case networkReceipt = "commander_network_receipt"
    /// Coordinator only.
    case networkOnline = "commander_network_online"
    /// Coordinator only.
    case networkThread = "commander_network_thread"
    /// Coordinator only.
    case networkBoard = "commander_network_board"
    case frontendTools = "commander_frontend_tools"
    case callFrontend = "commander_call_frontend"
    case delegateProtected = "commander_delegate_protected"
}

/// One helper verb the app sends. Each invocation is `commander-network tray <verb>` with one
/// JSON object on stdin. The helper serves more verbs than these: the catalog marks the app's.
enum MultiplayerVerb: String, Sendable, CaseIterable {
    case status
    case login
    case logout
    case profile
    case search
    case request
    case accept
    case grant
    case revoke
    /// Refuses a friend request sent to you. The relay drops the pending pair.
    case decline
    case resourceAdd = "resource-add"
    /// Changes a resource this Mac already offers. The panel uses it for a workspace inbox's
    /// Auto-start.
    case resourceUpdate = "resource-update"
    /// Stores a repository's GitHub token in the helper's Keychain. Never a `MultiplayerCommand`.
    case repoCredential = "repo-credential"
    /// The server list (increment 1). This and the `server-` verbs act on the device agent's list, not
    /// on one relay.
    case servers
    case serverProbe = "server-probe"
    case serverAdd = "server-add"
    case serverUpdate = "server-update"
    case serverRemove = "server-remove"
    case serverTrust = "server-trust"
    /// The tailnet this Mac is on. The `tailnet-` verbs also join one and list the relays tagged on it.
    /// They name no server.
    case tailnetStatus = "tailnet-status"
    case tailnetJoin = "tailnet-join"
    case tailnetRelays = "tailnet-relays"
    /// Relay discovery (MultiplayerDiscovery.swift): the relays found on the tailnet and the local
    /// network. `relay-discover-seen` marks them seen and `relay-join` adds one to the server list.
    /// These name no server.
    case relayDiscover = "relay-discover"
    case relayDiscoverSeen = "relay-discover-seen"
    case relayJoin = "relay-join"
    /// Membership requests (MultiplayerMembershipRequests.swift): asks a relay's admins to admit this
    /// account after a refused sign-in. `membership-request-status`, `admin-requests` and
    /// `admin-request-decide` are its status and an admin's list and answer. Each names a server.
    case membershipRequest = "membership-request"
    case membershipRequestStatus = "membership-request-status"
    case adminRequests = "admin-requests"
    case adminRequestDecide = "admin-request-decide"
    /// Social (increment 2), through `invite-create`. `contacts`, `activity`, `activity-seen` and
    /// `join` name no server.
    case presence
    case contacts
    case activity
    case avatar
    case membership
    case join
    case me
    case activitySeen = "activity-seen"
    case membershipSet = "membership-set"
    case inviteCreate = "invite-create"
    /// Share and consult (increment 3), through `apply-artifact`.
    case approvals
    case approve
    case deny
    case audit
    case send
    case sent
    case handoffs
    case thread
    case comment
    /// Reaches the relay's access-request routes. Groups, workspaces, cards, reputation, the directory
    /// and admin policy also travel through it.
    case relay
    case applyArtifact = "apply-artifact"
    /// The threads the person takes part in, sent and received, consults included. Read-only.
    case threads
    /// Live work (increment 4), through `review-post`. Review requests and suggestions travel through
    /// `send`.
    case watch
    case handover
    case handback
    case handovers
    case fanout
    /// A friend's declarative plugin pages (item 7.5), under the Watch grant on `resource`. The row's
    /// value is `{"pages": [{plugin, plugin_name, plugin_version, page, title}]}`.
    case pluginPages = "plugin-pages"
    /// One of a friend's declarative plugin pages (`plugin`, `page`) under the Watch grant on
    /// `resource`. The row's value is a PageView; read it again to follow it.
    case pluginPage = "plugin-page"
    /// A press on a friend's plugin page (`plugin`, `page`, `command`, args in `payload`). Needs the
    /// Watch grant and a current Control hand-over of `resource`. The row's value is `{"result":
    /// object}`.
    case pluginCommand = "plugin-command"
    case reviewPost = "review-post"
    /// Teams (increment 5), through `workspace-leave`. The `queue` verbs act on the device itself.
    case queue
    case queueAdd = "queue-add"
    case queueMerge = "queue-merge"
    case queueRemove = "queue-remove"
    /// A pull-request workspace's open pull requests, read by `gh` with the person's own login.
    case workspacePRs = "workspace-prs"
    case knowledgeShare = "knowledge-share"
    case knowledgeInstall = "knowledge-install"
    /// A relay's members and devices, for its admin. Read-only.
    case adminMembers = "admin-members"
    /// A workspace's members and their workers. Read-only.
    case workspaceCombined = "workspace-combined"
    /// A workspace's recommended plugins (item 7.3), for any participant. The row's value is
    /// `{"workspace": id, "plugins": [{id, repository, name, description?,
    /// publisher_key_fingerprint?}]}`, in the owner's order. Data only: it installs and consents to
    /// nothing. A relay without recommendations answers an error.
    case workspacePlugins = "workspace-plugins"
    /// Replace a workspace's recommended plugins with `plugins`, the whole list (at most 32; empty
    /// clears it). Only the workspace's owner may. The row's value is the new list.
    case workspacePluginsSet = "workspace-plugins-set"
    case workspaceEdit = "workspace-edit"
    case workspaceLeave = "workspace-leave"
    /// List configured AC Chat profiles and retained peers through the owner socket.
    case chatMailboxes = "chat-mailboxes"
    /// Read one page of sent or received AC Chat records in an explicit local relay, account, and peer
    /// scope.
    case chatMailboxPage = "chat-mailbox-page"
    /// Remote (increment 6): the web view this Mac serves on the tailnet. The `remote-` verbs name no
    /// server.
    case remoteEnable = "remote-enable"
    case remoteDisable = "remote-disable"
    case remoteDevices = "remote-devices"
    case remoteRevoke = "remote-revoke"
    case remoteRename = "remote-rename"
}
