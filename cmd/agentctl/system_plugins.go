package main

import (
	"agentcommander/internal/linear"
	"agentcommander/internal/provider"
	"agentcommander/internal/toolregistry"
)

// agentctl's composition root: the one place that names the compiled-in
// system plugins' subcommands, tools and companions, as SystemPlugins.all
// does for the app and internal/service/system_plugins.go does for the
// service. owners.txt marks this file root. It holds lists only; each
// command's code lives in its plugin's own file.

// systemCommands lists agentctl's subcommands in the order the usage text
// shows them. A command without a usage line can go anywhere.
func systemCommands() []command {
	return []command{
		startCommand,
		runCommand,
		projectCommand,
		catalogCommand,
		pluginsCommand,
		listCommand,
		showCommand,
		sessionCommand,
		terminalCommand,
		delegateCommand,
		delegateCodingCommand,
		integrateCommand,
		replyCommand,
		reconcileCommand,
		stopCommand,
		takeCommand,
		handBackCommand,
		followUpCommand,
		interruptCommand,
		stopWorkerCommand,
		apiCommand,
		mcpCommand,
		hostsCommand,
		relayCommand,
		serveCommand,
		appServerCommand,
		runnerCommand,
		runnerHistoryCommand,
		persistentACPCommand,
		acpBrokerProxyCommand,
		pluginACPCommand,
	}
}

// compiledTools are the first-party tools the service binds for its life.
func compiledTools(stateDir string) []toolregistry.Tool {
	return []toolregistry.Tool{linear.IssueRead(stateDir, nil)}
}

// compiledToolIDs are their IDs, which no plugin may claim.
func compiledToolIDs() []string { return []string{linear.IssueReadID} }

// compiledCompanions are the first-party MCP attachments the launcher offers.
func compiledCompanions() []toolregistry.Companion {
	return []toolregistry.Companion{provider.DevflowCompanion()}
}
