import Foundation

// The sample declarative page behind the design preview's "plugins-page" scenario and the
// renderer's tests. It is the MQTT panel's content written as a page tree (the vocabulary's test
// case: figures, a topic tree, a live list and a payload inspector), and it has one node of every
// kind. No plugin is installed for it and nothing here reaches the service.

enum PluginPageFixture {
    static let plugin = "example.plant"
    static let pluginName = "Plant Monitor"
    static let page = "example.plant.line"
    /// The preview's place for the page, inside the plugin's namespace as the registry requires.
    static let place = "example.plant.line1"
    /// What the place opens, as the registry resolves a real one (PluginPlacePage.swift).
    static let target = PluginPlaceTarget(place: place, plugin: plugin, pluginName: pluginName, page: page,
                                          title: "Line 1", kind: .declarative)

    private static func source(_ name: String) -> String { "\(plugin).\(name)" }
    private static func command(_ name: String) -> String { "\(plugin).\(name)" }

    static let payload = #"{"ts":"2026-11-27T19:59:59Z","value":218.4,"unit":"C","quality":"good","limit":215}"#

    static var topics: [ContractPageTreeNode] {
        func leaf(_ id: String, _ title: String, _ count: Int, tone: ContractTone? = nil) -> ContractPageTreeNode {
            ContractPageTreeNode(children: nil, count: count, detail: id, id: id, title: title, tone: tone)
        }
        func branch(_ id: String, _ title: String, _ children: [ContractPageTreeNode]) -> ContractPageTreeNode {
            ContractPageTreeNode(children: children, count: children.reduce(0) { $0 + ($1.count ?? 0) }, detail: id + "/#",
                                 id: id, title: title, tone: nil)
        }
        return [
            branch("plant", "plant", [
                branch("plant/line1", "line1", [
                    branch("plant/line1/oven", "oven", [
                        leaf("plant/line1/oven/temperature", "temperature", 6_140, tone: .attention),
                        leaf("plant/line1/oven/setpoint", "setpoint", 12)
                    ]),
                    branch("plant/line1/conveyor", "conveyor", [leaf("plant/line1/conveyor/speed", "speed", 6_102)]),
                    branch("plant/line1/alarms", "alarms", [leaf("plant/line1/alarms/active", "active", 41, tone: .failure)])
                ]),
                branch("plant/line2", "line2", [
                    branch("plant/line2/filler", "filler", [leaf("plant/line2/filler/state", "state", 208)]),
                    branch("plant/line2/scale", "scale", [leaf("plant/line2/scale/raw", "raw", 5_905)])
                ])
            ]),
            branch("office", "office", [leaf("office/hvac/state", "hvac/state", 14)])
        ]
    }

    static var messages: [ContractPageDataItems] {
        func item(_ seq: Int, _ second: Int, _ topic: String, _ detail: String, tone: ContractTone? = nil) -> ContractPageDataItems {
            ContractPageDataItems(detail: detail, id: "\(seq)", time: String(format: "2026-11-27T19:59:%02d.%03dZ", second, (seq * 37) % 1000),
                                  title: topic, tone: tone)
        }
        return [
            item(18_422, 59, "plant/line1/oven/temperature", payload, tone: .attention),
            item(18_421, 58, "plant/line1/conveyor/speed", #"{"value":1.82,"unit":"m/s","setpoint":1.8}"#),
            item(18_420, 57, "plant/line2/filler/state", "RUNNING"),
            item(18_419, 56, "plant/line1/oven/temperature", #"{"ts":"2026-11-27T19:59:56Z","value":218.1,"unit":"C","quality":"good","limit":215}"#, tone: .attention),
            item(18_418, 55, "plant/line2/scale/raw", "binary, 23 B"),
            item(18_417, 54, "plant/line1/alarms/active", #"[{"id":"A-1042","text":"Oven zone 3 over temperature","severity":2}]"#, tone: .failure),
            item(18_416, 52, "plant/line1/conveyor/speed", #"{"value":1.79,"unit":"m/s","setpoint":1.8}"#),
            item(18_415, 51, "plant/line1/oven/temperature", #"{"ts":"2026-11-27T19:59:51Z","value":217.6,"unit":"C","quality":"good","limit":215}"#, tone: .attention),
            item(18_414, 49, "plant/line2/filler/state", "RUNNING"),
            item(18_413, 48, "plant/line1/oven/setpoint", #"{"value":210,"unit":"C","by":"hmi-2"}"#),
            item(18_412, 46, "plant/line1/conveyor/speed", #"{"value":1.81,"unit":"m/s","setpoint":1.8}"#),
            item(18_411, 44, "plant/line2/scale/raw", "binary, 23 B")
        ]
    }

    /// The page tree: one node of every kind.
    static var tree: ContractPageTree {
        func node(_ kind: ContractPageNodeKind, id: String? = nil, title: String? = nil) -> ContractPageNode {
            ContractPageNode(actions: nil, children: nil, chips: nil, columns: nil, command: nil, control: nil, data: nil,
                             detail: nil, empty: nil, format: nil, id: id, kicker: nil, kind: kind, schema: nil, source: nil,
                             submit: nil, subtitle: nil, symbol: nil, title: title, tone: nil)
        }
        func setting(_ id: String, _ title: String, _ detail: String, _ control: ContractPageNodeControl, value: ContractJSON?) -> ContractPageNode {
            var row = node(.settingRow, id: id, title: title)
            row.detail = detail
            row.control = control
            row.data = ContractPageData(value: value)
            return row
        }

        var header = node(.pageHeader, id: "header", title: "Line 1")
        header.subtitle = "Plant Monitor 0.3.0 on the packing hall broker, mirroring 2 sources. 18,422 messages recorded."
        header.actions = [
            ContractPageAction(args: nil, command: command("refresh"), label: "Refresh", symbol: "arrow.clockwise"),
            ContractPageAction(args: .object(["line": .string("line1")]), command: command("acknowledge"),
                               label: "Acknowledge alarms", symbol: "bell.slash")
        ]

        var facts = node(.factColumn, id: "figures")
        facts.source = source("figures")

        var callout = node(.callout, id: "alarm", title: "Oven zone 3 is over temperature")
        callout.symbol = "thermometer.high"
        callout.tone = .attention
        callout.detail = "218.4 °C against a limit of 215 °C since 19:41. The line keeps running; this note stays while the reading is above the limit."

        var chips = node(.filterChips, id: "filters")
        chips.command = command("filter")
        chips.chips = [
            ContractPageNodeChips(id: "line", name: "Line", options: ["Line 1", "Line 2", "Every line"], symbol: "point.3.connected.trianglepath.dotted"),
            ContractPageNodeChips(id: "kind", name: "Kind", options: ["Every kind", "Readings", "Alarms", "State"], symbol: "tag"),
            ContractPageNodeChips(id: "window", name: "Window", options: ["Last 5 minutes", "Last hour", "Today"], symbol: "clock")
        ]
        chips.data = ContractPageData(value: .object(["line": .string("Line 1"), "window": .string("Last 5 minutes")]))

        var inspector = node(.inspector, id: "payload")
        inspector.source = source("shown")
        inspector.format = .json
        inspector.empty = "Choose a message to read its payload."
        var log = node(.logTail, id: "log", title: "Plugin log")
        log.source = source("log")
        var aside = node(.aside, id: "message", title: "temperature")
        aside.children = [inspector, log]

        var topicTree = node(.tree, id: "topics", title: "Topics")
        topicTree.source = source("topics")
        topicTree.command = command("choose-topic")
        topicTree.empty = "No topic yet. Topics appear as clients publish."

        var list = node(.liveList, id: "messages", title: "Messages")
        list.source = source("messages")
        list.command = command("show-message")
        list.empty = "No message recorded yet."

        var table = node(.dataTable, id: "sources", title: "Sources")
        table.columns = [
            ContractPageNodeColumns(title: "Source", weight: 2), ContractPageNodeColumns(title: "Prefix", weight: 1),
            ContractPageNodeColumns(title: "Broker", weight: 2.5), ContractPageNodeColumns(title: "Messages", weight: 1),
            ContractPageNodeColumns(title: "Added by", weight: 1.5)
        ]
        table.command = command("choose-source")
        table.data = ContractPageData(rows: [
            ContractPageDataRows(cells: ["Plant floor", "plant/", "mqtt://plant-broker.example:1883", "18,408", "dana"], id: "a1", tone: .working),
            ContractPageDataRows(cells: ["Office BMS", "office/", "mqtt://office-broker.example:1883", "14", "lee"], id: "b2", tone: .failure)
        ], selection: "a1")

        var form = node(.schemaForm, id: "limit", title: "Alarm limit")
        form.detail = "The plugin raises the alarm note while a zone reads above its limit."
        form.schema = .object([
            "type": .string("object"),
            "required": .array([.string("zone"), .string("limit")]),
            "additionalProperties": .bool(false),
            "properties": .object([
                "zone": .object(["type": .string("string"), "title": .string("Zone"),
                                 "enum": .array([.string("Zone 1"), .string("Zone 2"), .string("Zone 3")])]),
                "limit": .object(["type": .string("number"), "title": .string("Limit in °C"), "minimum": .number(50), "maximum": .number(300)]),
                "notify": .object(["type": .string("boolean"), "title": .string("Ask in Needs you"),
                                   "description": .string("Adds a row to Needs you when the limit is passed.")]),
                "note": .object(["type": .string("string"), "title": .string("Note"), "maxLength": .number(120)])
            ])
        ])
        form.submit = ContractPageAction(args: nil, command: command("save-limit"), label: "Save limit", symbol: nil)
        form.data = ContractPageData(value: .object(["zone": .string("Zone 3"), "limit": .number(215), "notify": .bool(true)]))

        return ContractPageTree(nodes: [
            header, facts, callout, chips, aside, topicTree, list, table,
            setting("record", "Record payloads", "Keep each message’s payload, not only its topic and size.",
                    ContractPageNodeControl(command: command("set-record"), label: nil, options: nil, type: .toggle), value: .bool(true)),
            setting("retention", "Keep messages for", "Older messages leave the list and the plugin’s store.",
                    ContractPageNodeControl(command: command("set-retention"), label: nil, options: ["1 hour", "1 day", "7 days", "30 days"], type: .menu),
                    value: .string("7 days")),
            setting("clear", "Clear recorded messages", "Empties the list and the topic counts. The brokers keep their retained messages.",
                    ContractPageNodeControl(command: command("clear"), label: "Clear…", options: nil, type: .button), value: nil),
            form
        ], title: "Line 1")
    }

    static var sources: [ContractPageSource] {
        func fact(_ label: String, _ value: String, _ tone: ContractTone? = nil) -> ContractPageDataFacts {
            ContractPageDataFacts(label: label, tone: tone, value: value)
        }
        func field(_ label: String, _ value: String) -> ContractPageDataFields { ContractPageDataFields(label: label, value: value) }
        return [
            ContractPageSource(dropped: 0, revision: 4, source: source("figures"), value: ContractPageData(facts: [
                fact("broker", "Running", .working), fact("uptime", "9h 14m"), fact("clients", "4"), fact("subscriptions", "9"),
                fact("received", "18,422"), fact("sent", "51,907"), fact("retained", "6"), fact("alarms", "1", .attention)
            ])),
            ContractPageSource(dropped: 0, revision: 12, source: source("topics"),
                               value: ContractPageData(nodes: topics, selection: "plant/line1/oven")),
            ContractPageSource(dropped: 37, revision: 310, source: source("messages"),
                               value: ContractPageData(items: messages, selection: "18422")),
            ContractPageSource(dropped: 0, revision: 9, source: source("shown"), value: ContractPageData(fields: [
                field("Topic", "plant/line1/oven/temperature"), field("Time", "27 Nov 2026 19:59:59.614"), field("QoS", "1"),
                field("Retain", "No"), field("Size", "85 B"), field("Client", "plc-line1")
            ], text: payload)),
            ContractPageSource(dropped: 0, revision: 3, source: source("log"), value: ContractPageData(lines: [
                "19:41:10 alarm raised: oven zone 3 at 215.2 C",
                "19:41:10 note shown on page example.plant.line",
                "19:52:03 source office reconnect failed: connection refused",
                "19:59:59 recorded 18422 messages, 9 topics"
            ]))
        ]
    }

    static var view: ContractPageView {
        ContractPageView(page: page, plugin: plugin, revision: 3, sources: sources, title: "Line 1", tree: tree, version: "0.3.0")
    }

    /// The page as the service last sent it.
    @MainActor static func feed() -> PluginPageFeed {
        PluginPageFeed(fixture: view, pluginName: pluginName)
    }

    /// The same page after the service stopped answering and a press was refused.
    @MainActor static func stale() -> PluginPageFeed {
        PluginPageFeed(fixture: view, pluginName: pluginName, link: .stale,
                       failure: PluginPageFeed.sentence(for: ServiceStatusError(status: 504, message: "the plugin did not answer in time"),
                                                        plugin: pluginName))
    }

    /// The page opened while the service is down: nothing was read.
    @MainActor static func unread() -> PluginPageFeed {
        PluginPageFeed(fixture: nil, pluginName: pluginName, link: .connecting)
    }

    /// A page that can't be shown: its plugin is disabled.
    @MainActor static func unavailable() -> PluginPageFeed {
        PluginPageFeed(fixture: nil, pluginName: pluginName,
                       link: .unavailable(PluginPageFeed.sentence(for: PluginPageStream.Failure.missing, plugin: pluginName)))
    }
}
