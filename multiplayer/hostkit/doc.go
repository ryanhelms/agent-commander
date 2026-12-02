// Package hostkit holds host installation code shared by agentctl and
// commander-relay. It is its own module so that both the root Commander
// module and the multiplayer module can import it. Shared private storage uses
// a narrow platform-system dependency and must not depend on feature packages.
package hostkit
