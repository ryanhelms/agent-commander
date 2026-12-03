package main

import (
	"context"

	"agentcommander/internal/localapi"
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
		workspaceCommand,
		runProtectedCommand,
		projectCommand,
		catalogCommand,
		pluginsCommand,
		listToolsCommand,
		listCommand,
		showCommand,
		statusCommand,
		sessionCommand,
		terminalCommand,
		delegateCommand,
		delegateCodingCommand,
		delegateProtectedCommand,
		integrateCommand,
		withdrawQuestionCommand,
		resultCommand,
		commitCommand,
		frontendToolsCommand,
		askCommand,
		replyCommand,
		waitCommand,
		reconcileCommand,
		stopCommand,
		takeCommand,
		handBackCommand,
		followUpCommand,
		sendCommand,
		interruptCommand,
		stopWorkerCommand,
		apiCommand,
		callToolCommand,
		callFrontendCommand,
		mcpCommand,
		networkDiscoverCommand,
		networkInboxCommand,
		networkOnlineCommand,
		networkReceiptCommand,
		networkBoardListCommand,
		hostsCommand,
		relayCommand,
		serveCommand,
		appServerCommand,
		runnerCommand,
		workerGatewayStdioCommand,
		runnerHistoryCommand,
		persistentACPCommand,
		acpBrokerProxyCommand,
		pluginACPCommand,
	}
}

func systemStartup() serviceStartup {
	return serviceStartup{
		openLauncher: func(ctx context.Context, paths localapi.Paths, binary string) (serviceHandlerBuilder, func(), error) {
			companions, err := systemCompanions()
			if err != nil {
				return nil, nil, err
			}
			return openAgentLauncher(ctx, paths, binary, companions)
		},
		prepareAccess: prepareHostedAccess,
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
