package main

import (
	"agentcommander/internal/provider"
	"agentcommander/internal/service"
	"agentcommander/internal/toolregistry"
)

// agentctl's composition root assembles system plugin registrations.
// Each command's code lives in its plugin's own file.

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

// compiledToolIDs returns the scoped tool IDs reserved for system plugins.
func compiledToolIDs() []string { return service.CompiledToolIDs() }

// systemCompanions registers the first-party attachments for the launcher.
func systemCompanions() (*toolregistry.CompanionRegistry, error) {
	registry := new(toolregistry.CompanionRegistry)
	if err := provider.RegisterCompanions(registry); err != nil {
		return nil, err
	}
	return registry, nil
}
