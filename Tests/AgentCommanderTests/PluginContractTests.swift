import Foundation
import Testing

@testable import AgentCommander

/// The generated contract types read the contract's own valid examples.
struct PluginContractTests {
    private static let examples = URL(fileURLWithPath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
        .appendingPathComponent("plugin-api/examples")

    private func roundTrip<T: Codable & Equatable>(_ type: T.Type, _ name: String) throws {
        let folder = Self.examples.appendingPathComponent(name).appendingPathComponent("valid")
        let files = try FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)
        #expect(!files.isEmpty)
        for file in files {
            let value = try JSONDecoder().decode(type, from: Data(contentsOf: file))
            let again = try JSONDecoder().decode(type, from: JSONEncoder().encode(value))
            #expect(value == again, "\(name)/\(file.lastPathComponent)")
        }
    }

    @Test func generatedTypesReadTheValidExamples() throws {
        try roundTrip(ContractManifestV1.self, "manifest-v1")
        try roundTrip(ContractManifestV2.self, "manifest-v2")
        try roundTrip(ContractNavMode.self, "nav-mode")
        try roundTrip(ContractNavGroup.self, "nav-group")
        try roundTrip(ContractNavPlace.self, "nav-place")
        try roundTrip(ContractPage.self, "page")
        try roundTrip(ContractTheme.self, "theme")
        try roundTrip(ContractThemeTokens.self, "theme-tokens")
        try roundTrip(ContractLayout.self, "layout")
        try roundTrip(ContractCommand.self, "command")
        try roundTrip(ContractRoute.self, "route")
        try roundTrip(ContractEvent.self, "event")
        try roundTrip(ContractTool.self, "tool")
        try roundTrip(ContractStateSection.self, "state-section")
    }

    @Test func pluginDefinedPointsSurviveARoundTrip() throws {
        let json = Data(#"{"tools":[],"teams.workspace_tools":[{"place":"a"}]}"#.utf8)
        let contributes = try JSONDecoder().decode(ContractManifestV2Contributes.self, from: json)
        #expect(contributes.extensions["teams.workspace_tools"] == [.object(["place": .string("a")])])
        let again = try JSONDecoder().decode(ContractManifestV2Contributes.self, from: JSONEncoder().encode(contributes))
        #expect(again == contributes)
    }
}
