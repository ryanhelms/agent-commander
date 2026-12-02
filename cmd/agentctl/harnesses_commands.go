package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"agentcommander/internal/catalog"
	"agentcommander/internal/harness"
	"agentcommander/internal/provider"
)

// The Harnesses system plugin's agentctl subcommands: the ACP adapter
// catalog and the ACP processes the launcher starts. They moved out of
// main.go unchanged; the composition root (system_plugins.go) lists them.

var catalogCommand = command{
	name: "catalog",
	usage: `  agentctl catalog list [HTTPS_URL ...]   List ACP adapter catalog metadata
  agentctl catalog stage-binary URL ID VERSION ENTRY SIGNATURE PUBLIC_KEY
                                         Verify and stage a catalog binary
  agentctl catalog stage-package URL ID VERSION npm|python ENTRY SIGNATURE PUBLIC_KEY
                                         Verify and stage an offline package bundle
  agentctl catalog activate STAGE PUBLISHER_KEY_SHA256
                                         Activate a staged binary
  agentctl catalog rollback ID            Restore the previous binary pin
  agentctl catalog updates                List verified, staged updates
  agentctl catalog update-source ID ENTRY_URL SIGNATURE_URL PUBLIC_KEY
                                         Configure the pinned publisher's HTTPS proof endpoints
  agentctl catalog refresh ID             Check and stage a verified update
  agentctl catalog harnesses-source ENTRY_URL SIGNATURE_URL PUBLIC_KEY
                                         Pin the publisher and proof endpoints for Harnesses
  agentctl catalog harnesses-refresh      Refresh the verified Harnesses catalog`,
	run: func(ctx context.Context, env commandEnv, args []string) error {
		if len(args) > 1 && args[1] == "update-source" {
			if len(args) != 6 {
				return errors.New("usage: agentctl catalog update-source ID ENTRY_URL SIGNATURE_URL PUBLIC_KEY")
			}
			key, err := readCatalogProof(args[5])
			if err != nil {
				return err
			}
			return catalog.SetUpdateSource(ctx, env.paths.State, args[2], args[3], args[4], key)
		}
		if len(args) > 1 && args[1] == "refresh" {
			if len(args) != 3 {
				return errors.New("usage: agentctl catalog refresh ID")
			}
			update, err := catalog.Refresh(ctx, env.paths.State, args[2])
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(update)
		}
		if len(args) > 1 && args[1] == "harnesses-source" {
			if len(args) != 5 {
				return errors.New("usage: agentctl catalog harnesses-source ENTRY_URL SIGNATURE_URL PUBLIC_KEY")
			}
			key, err := readCatalogProof(args[4])
			if err != nil {
				return err
			}
			return harness.SetSignedCatalogSource(ctx, env.paths.State, args[2], args[3], key)
		}
		if len(args) > 1 && args[1] == "harnesses-refresh" {
			if len(args) != 2 {
				return errors.New("usage: agentctl catalog harnesses-refresh")
			}
			receipt, err := harness.RefreshSignedCatalog(ctx, env.paths.State)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(receipt)
		}
		if len(args) == 9 && args[1] == "stage-package" {
			if args[5] != "npm" && args[5] != "python" {
				return errors.New("package manager must be npm or python")
			}
			return stageCatalogRelease(ctx, env.paths.State, args[2:5], args[5], args[6:])
		}
		if len(args) == 2 && args[1] == "updates" {
			updates, err := catalog.Updates(env.paths.State)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(updates)
		}
		if len(args) == 4 && args[1] == "activate" {
			installed, err := catalog.Activate(ctx, env.paths.State, args[2], args[3])
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(installed)
		}
		if len(args) == 3 && args[1] == "rollback" {
			installed, err := catalog.Rollback(ctx, env.paths.State, args[2])
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(installed)
		}
		if len(args) > 1 && args[1] == "stage-binary" {
			if len(args) != 8 {
				return errors.New("usage: agentctl catalog stage-binary URL ID VERSION ENTRY SIGNATURE PUBLIC_KEY")
			}
			return stageCatalogRelease(ctx, env.paths.State, args[2:5], "", args[5:])
		}
		if len(args) < 2 || args[1] != "list" {
			return errors.New("usage: agentctl catalog list [HTTPS_URL ...]")
		}
		sources := args[2:]
		if len(sources) == 0 {
			sources = []string{catalog.DefaultURL}
		}
		snapshots := make([]catalog.Snapshot, 0, len(sources))
		for _, source := range sources {
			snapshot, err := catalog.Read(ctx, source)
			if err != nil {
				return fmt.Errorf("read ACP catalog: %w", err)
			}
			snapshots = append(snapshots, snapshot)
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(snapshots)
	},
}

var acpBrokerProxyCommand = command{
	name: "acp-broker-proxy",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		if len(args) != 1 {
			return errors.New("ACP broker proxy takes no arguments")
		}
		return provider.RunACPBrokerProxy(ctx, os.Stdin, os.Stdout)
	},
}

// The runner starts a plugin's harness adapter through this.
var pluginACPCommand = command{
	name: "plugin-acp",
	run: func(ctx context.Context, _ commandEnv, args []string) error {
		return provider.RunPluginACP(ctx, args[1:])
	},
}

func stageCatalogRelease(ctx context.Context, stateDir string, release []string, manager string, proofPaths []string) error {
	var proof catalog.BinaryProof
	fields := []*[]byte{&proof.Manifest, &proof.Signature, &proof.PublicKey}
	for i, field := range fields {
		data, err := readCatalogProof(proofPaths[i])
		if err != nil {
			return err
		}
		*field = data
	}
	snapshot, err := catalog.Read(ctx, release[0])
	if err != nil {
		return err
	}
	dir := filepath.Join(stateDir, "catalog", "staged")
	var staged catalog.StagedBinary
	if manager == "" {
		staged, err = catalog.StageBinary(ctx, dir, snapshot, release[1], release[2], proof)
	} else {
		staged, err = catalog.StagePackage(ctx, dir, snapshot, release[1], release[2], manager, proof)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(staged)
}

func readCatalogProof(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const maxBytes = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("catalog proof file exceeds 64 KiB")
	}
	return data, nil
}
