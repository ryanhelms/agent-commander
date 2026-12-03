import Foundation

// ATOMIC LEVEL: Foundations (theme layer, themes as contributions). No component is defined here.
// A theme reaches the app through the contribution registry (plugin platform, item 2.3).
//
//   ThemeContribution            one theme on offer: its tokens and a line that describes it
//   ThemeCatalog                 the themes registered now, in the order Preferences lists them,
//                                and the theme in force for a stored choice
//   ContributionRegistry.themes  the merge of system and third-party themes
//   Theme.init(id:name:tokens:)  a third-party token file as a Theme
//
// The rules:
//   1. System themes come first, in registration order. They are compiled in, so they draw with
//      the service stopped.
//   2. Third-party themes follow, by plugin name and then plugin ID, each plugin's in the order
//      the service sent them. They come from the mirror, so the cached ones draw offline.
//   3. An ID is taken once. System themes claim theirs first; a later duplicate is left out, and
//      so is a third-party theme whose ID is neither its plugin's ID nor starts with it and a dot
//      (the service's own rule at install).
//   4. A third-party theme without tokens, or with tokens that can't be read as every role, is
//      left out. The service refuses such a file at install; the app checks again.
//   5. A stored choice that names no registered theme draws the built-in default. The stored
//      choice is left as it is, so the theme is back when its plugin is.
//   6. The token contract (plugin-api/theme-tokens.schema.json) does not carry `color.tertiary`
//      or `space.statusDot` yet. A third-party theme draws its own `secondary` as `tertiary`,
//      which its author already chose as a reading ink, and the 6 pt status dot drawn before
//      the role existed. When the contract gains the roles, read them here and drop this rule.
//   7. Nor does it carry the main window's frame: the `shell` group and the `style` forms
//      `readoutForm`, `tabForm` and `crumbCase`. A third-party theme draws the frame from the
//      roles it does have (`Theme.Shell.contract`), with readouts and tabs as cells and the crumb
//      as the page wrote it: what it drew before the roles existed.

/// One theme on offer.
struct ThemeContribution: Identifiable, Equatable, Sendable {
    let theme: Theme
    /// What the theme looks like or where it comes from, for the person choosing it.
    let detail: String

    var id: ThemeID { theme.id }
}

/// The themes registered now.
struct ThemeCatalog: Equatable, Sendable {
    /// In the order Preferences lists them.
    let options: [ThemeContribution]

    init(options: [ThemeContribution]) { self.options = options }

    init(registry: ContributionRegistry) { self.init(options: registry.themes) }

    /// The system themes only: what the app offers before the mirror has anything.
    static let system = ThemeCatalog(registry: .system)

    func holds(_ id: ThemeID) -> Bool { options.contains { $0.id == id } }

    /// The theme to draw for a choice: the chosen theme while it is registered, the built-in
    /// default otherwise.
    func theme(for choice: ThemeID) -> Theme {
        options.first { $0.id == choice }?.theme ?? options.first { $0.id == ThemeChoice.fallback }?.theme ?? .named(ThemeChoice.fallback)
    }
}

extension ContributionRegistry {
    /// The point whose entries are themes.
    static let themesPoint = "themes"

    /// Every registered theme, by the rules at the top of this file.
    var themes: [ThemeContribution] {
        var taken = Set<ThemeID>()
        var result = systemPlugins.flatMap(\.themes).filter { taken.insert($0.id).inserted }
        let plugins = thirdParty.sorted {
            let byName = $0.name.localizedCaseInsensitiveCompare($1.name)
            return byName == .orderedSame ? $0.id < $1.id : byName == .orderedAscending
        }
        for plugin in plugins {
            for value in plugin.points[Self.themesPoint] ?? [] {
                guard let entry = Self.themeEntry(value), Self.owns(plugin.id, entry.id), let tokens = entry.tokens,
                      let theme = Theme(id: ThemeID(rawValue: entry.id), name: entry.title, tokens: tokens),
                      taken.insert(theme.id).inserted else { continue }
                result.append(ThemeContribution(theme: theme, detail: "From the \(plugin.name) plugin."))
            }
        }
        return result
    }

    private static func themeEntry(_ value: ContractJSON) -> ContractTheme? {
        guard let data = try? JSONEncoder().encode(value) else { return nil }
        return try? JSONDecoder().decode(ContractTheme.self, from: data)
    }
}

// MARK: - A token file as a Theme

extension Theme {
    /// A third-party theme from its token file (plugin-api/theme-tokens.schema.json). Nil when a
    /// value can't be read: a colour that is neither `#RRGGBB` nor a colour role of the same
    /// theme, a type alias that names no type role, or a size below zero.
    ///
    /// The schema lets every fill be a gradient. Only the roles `Theme` holds as a `ThemeFill`
    /// draw one; any other fill role draws a gradient's first stop.
    ///
    /// `color.tertiary` and `space.statusDot` are not in the contract yet and are derived (rule 6),
    /// and so is the main window's frame (rule 7).
    init?(id: ThemeID, name: String, tokens: ContractThemeTokens) {
        let read = ThemeTokenReader(tokens: tokens)
        let c = tokens.color, s = tokens.surface, t = tokens.type, p = tokens.pageType, w = tokens.wall
        guard
            let window = read.color(c.window), let panel = read.color(c.panel), let well = read.color(c.well),
            let hair = read.color(c.hair), let border = read.color(c.border), let foreground = read.color(c.foreground),
            let secondary = read.color(c.secondary), let focus = read.color(c.focus), let working = read.color(c.working),
            let attention = read.color(c.attention), let failure = read.color(c.failure),
            let selection = read.color(c.selection), let onAccent = read.color(c.onAccent), let live = read.color(c.live),
            let strongSecondary = read.color(tokens.contrast.strongSecondary),
            let strongBorder = read.color(tokens.contrast.strongBorder),
            let material = Theme.Material.Window(rawValue: tokens.material.window.rawValue),
            let windowFill = read.flat(tokens.material.windowFill), let canvasFill = read.fill(tokens.material.canvasFill),
            let opaqueCanvasFill = read.flat(tokens.material.opaqueCanvasFill)
        else { return nil }
        guard
            let panelFill = read.fill(s.panelFill), let panelEdge = read.color(s.panelEdge), let panelShadow = read.shadow(s.panelShadow),
            let markFill = read.flat(s.markFill), let markEdge = read.color(s.markEdge),
            let fieldFill = read.flat(s.fieldFill), let fieldEdge = read.color(s.fieldEdge),
            let controlFill = read.fill(s.controlFill), let controlEdge = read.color(s.controlEdge),
            let controlInk = read.color(s.controlInk),
            let primaryFill = read.fill(s.primaryFill), let primaryEdge = read.color(s.primaryEdge),
            let chipFill = read.flat(s.chipFill), let tagFill = read.flat(s.tagFill), let tagEdge = read.color(s.tagEdge),
            let selectedFill = read.fill(s.selectedFill), let selectedEdge = read.color(s.selectedEdge),
            let unselectedFill = read.flat(s.unselectedFill), let unselectedEdge = read.color(s.unselectedEdge),
            let footerFill = read.flat(s.footerFill), let headerFill = read.flat(s.headerFill)
        else { return nil }
        guard
            let softInk = read.color(s.softInk), let quietInk = read.color(s.quietInk),
            let attentionFill = read.flat(s.attentionFill), let attentionEdge = read.color(s.attentionEdge),
            let highlightFill = read.flat(s.highlightFill), let highlightInk = read.color(s.highlightInk),
            let hitFill = read.flat(s.hitFill), let hitMarker = read.color(s.hitMarker), let switchTint = read.color(s.switchTint),
            let buttonShape = Theme.Style.ButtonShape(rawValue: tokens.style.buttonShape.rawValue),
            let statusMark = Theme.Style.StatusMark(rawValue: tokens.style.statusMark.rawValue),
            let switchShape = Theme.Style.SwitchShape(rawValue: tokens.style.switchShape.rawValue),
            let curve = Theme.Motion.Curve(rawValue: tokens.motion.curve.rawValue)
        else { return nil }
        guard
            let title = read.font(t.title), let nameType = read.font(t.name), let body = read.font(t.body),
            let sub = read.font(t.sub), let heading = read.font(t.heading), let state = read.font(t.state),
            let data = read.font(t.data), let mono = read.font(t.mono), let label = read.font(t.label),
            let fingerprint = read.font(t.fingerprint), let figure = read.font(t.figure),
            let pageTitle = read.font(p.pageTitle), let detailTitle = read.font(p.detailTitle),
            let sectionTitle = read.font(p.sectionTitle), let groupTitle = read.font(p.groupTitle),
            let control = read.font(p.control), let meta = read.font(p.meta)
        else { return nil }
        guard
            let headingType = read.font(w.headingType), let headingInk = read.color(w.headingInk),
            let countType = read.font(w.countType), let countInk = read.color(w.countInk),
            let countFill = read.flat(w.countFill), let countEdge = read.color(w.countEdge),
            let groupTitleType = read.font(w.groupTitleType), let groupNoteType = read.font(w.groupNoteType),
            let groupFill = read.flat(w.groupFill), let groupEdge = read.color(w.groupEdge)
        else { return nil }

        let r = tokens.radius, l = tokens.line, sp = tokens.space, m = tokens.motion
        let sizes = [r.tile, r.control, r.chip, l.hairline, l.selectedMarker, l.focusedField,
                     sp.sectionInset, sp.bandTop, sp.bandBottom, sp.sectionGap, sp.controlHeight, sp.controlHeightLarge,
                     sp.fieldHeight, sp.rowIcon, sp.tabHeight, sp.chipHeightMin, sp.chipHeightMax, sp.pageInset, sp.rowHeight,
                     w.countRadius, w.groupRadius, m.fast, m.standard, m.slow, m.pulse]
        guard sizes.allSatisfy({ $0.isFinite && $0 >= 0 }), m.travel.isFinite else { return nil }

        let line = Line(hairline: l.hairline, selectedMarker: l.selectedMarker, focusedField: l.focusedField)
        self.init(
            id: id, name: name,
            color: Colors(window: window, panel: panel, well: well, hair: hair, border: border, foreground: foreground,
                          secondary: secondary, tertiary: secondary, focus: focus, working: working,
                          attention: attention, failure: failure, selection: selection, onAccent: onAccent, live: live),
            contrast: Contrast(strongSecondary: strongSecondary, strongBorder: strongBorder),
            material: Material(window: material, windowFill: windowFill, canvasFill: canvasFill, opaqueCanvasFill: opaqueCanvasFill),
            surface: Surface(panelFill: panelFill, panelEdge: panelEdge, panelShadow: panelShadow,
                             markFill: markFill, markEdge: markEdge, fieldFill: fieldFill, fieldEdge: fieldEdge,
                             controlFill: controlFill, controlEdge: controlEdge, controlInk: controlInk,
                             primaryFill: primaryFill, primaryEdge: primaryEdge,
                             chipFill: chipFill, tagFill: tagFill, tagEdge: tagEdge,
                             selectedFill: selectedFill, selectedEdge: selectedEdge,
                             unselectedFill: unselectedFill, unselectedEdge: unselectedEdge,
                             footerFill: footerFill, headerFill: headerFill, softInk: softInk, quietInk: quietInk,
                             attentionFill: attentionFill, attentionEdge: attentionEdge,
                             highlightFill: highlightFill, highlightInk: highlightInk,
                             hitFill: hitFill, hitMarker: hitMarker, switchTint: switchTint),
            style: Style(buttonShape: buttonShape, statusMark: statusMark, switchShape: switchShape),
            radius: Radius(tile: r.tile, control: r.control, chip: r.chip),
            line: line,
            type: TypeScale(title: title, name: nameType, body: body, sub: sub, heading: heading, state: state, data: data,
                            mono: mono, label: label, fingerprint: fingerprint, figure: figure),
            pageType: PageType(pageTitle: pageTitle, detailTitle: detailTitle, sectionTitle: sectionTitle,
                               groupTitle: groupTitle, control: control, meta: meta),
            space: Space(sectionInset: sp.sectionInset, bandTop: sp.bandTop, bandBottom: sp.bandBottom, sectionGap: sp.sectionGap,
                         controlHeight: sp.controlHeight, controlHeightLarge: sp.controlHeightLarge,
                         fieldHeight: sp.fieldHeight, rowIcon: sp.rowIcon, tabHeight: sp.tabHeight,
                         chipHeightMin: sp.chipHeightMin, chipHeightMax: sp.chipHeightMax,
                         pageInset: sp.pageInset, rowHeight: sp.rowHeight, statusDot: Theme.contractStatusDot),
            shell: Shell.contract(
                floats: material == .glass, well: well, hair: hair, foreground: foreground, secondary: secondary,
                clear: window.opacity(0), selectedFill: selectedFill, selectedEdge: selectedEdge, softInk: softInk,
                controlRadius: r.control, selectedMarker: line.selectedMarker, sectionGap: sp.sectionGap,
                heading: heading, label: label),
            wall: Wall(headingType: headingType, headingInk: headingInk, countType: countType, countInk: countInk,
                       countFill: countFill, countEdge: countEdge, countRadius: w.countRadius,
                       groupTitleType: groupTitleType, groupNoteType: groupNoteType,
                       groupFill: groupFill, groupEdge: groupEdge, groupRadius: w.groupRadius),
            motion: Motion(fast: m.fast, standard: m.standard, slow: m.slow, pulse: m.pulse, travel: m.travel, curve: curve))
    }
}

extension Theme {
    /// The status dot of a theme whose token file has no `space.statusDot`.
    static let contractStatusDot: CGFloat = 6
}

extension Theme.Shell {
    /// The main-window frame of a theme whose token file has no `shell` group: what the frame
    /// drew from the contract's own roles before the group existed. A glass window floats its
    /// navigation and parts its groups with space; an opaque one docks it on the well and rules
    /// them off. Console and Black glass hold exactly these values (ThemeContributionsTests).
    static func contract(floats: Bool, well: ThemeColor, hair: ThemeColor, foreground: ThemeColor, secondary: ThemeColor,
                         clear: ThemeColor, selectedFill: ThemeFill, selectedEdge: ThemeColor, softInk: ThemeColor,
                         controlRadius: CGFloat, selectedMarker: CGFloat, sectionGap: CGFloat,
                         heading: ThemeFont, label: ThemeFont) -> Theme.Shell {
        Theme.Shell(navigationFill: well, navigationRule: 1, canvasRadius: floats ? ShellLayout.floatingCanvasRadius : 0,
                    railCell: ShellLayout.railCell, railCellRadius: controlRadius, railCellFill: clear,
                    railSelectedFill: selectedFill, rowSelectedFill: selectedFill,
                    rowSelectedEdge: selectedEdge, rowMarker: selectedMarker,
                    groupRule: floats ? 0 : 1,
                    groupGap: floats ? sectionGap - ShellLayout.groupRulePad : ShellLayout.groupRulePad * 2 + 1,
                    groupType: heading, groupInk: secondary,
                    countType: label, countInk: foreground, countFill: hair,
                    crumbType: label, crumbInk: softInk)
    }
}

/// Reads the values of one token file. A colour may name a colour role of the same file and a
/// type may name a type role, as design/system/tokens.json does.
private struct ThemeTokenReader {
    private let roles: [String: String]
    private let types: [String: ContractJSON]

    init(tokens: ContractThemeTokens) {
        let c = tokens.color, t = tokens.type
        roles = ["window": c.window, "panel": c.panel, "well": c.well, "hair": c.hair, "border": c.border,
                 "foreground": c.foreground, "secondary": c.secondary, "focus": c.focus, "working": c.working,
                 "attention": c.attention, "failure": c.failure, "selection": c.selection, "onAccent": c.onAccent,
                 "live": c.live]
        types = ["title": t.title, "name": t.name, "body": t.body, "sub": t.sub, "heading": t.heading, "state": t.state,
                 "data": t.data, "mono": t.mono, "label": t.label, "fingerprint": t.fingerprint, "figure": t.figure]
    }

    /// "#RRGGBB", "#RRGGBB@0.5", "role" or "role@0.5". A role that has its own opacity can't take
    /// another, and a role can't name another role.
    func color(_ text: String) -> ThemeColor? {
        let parts = text.split(separator: "@", maxSplits: 1, omittingEmptySubsequences: false).map(String.init)
        var opacity: Double?
        if parts.count == 2 {
            guard let value = Double(parts[1]), value.isFinite, (0...1).contains(value) else { return nil }
            opacity = value
        }
        if let hex = Self.hex(parts[0]) { return ThemeColor(hex: hex, opacity: opacity ?? 1) }
        guard let role = roles[parts[0]], role.hasPrefix("#"), let base = color(role) else { return nil }
        guard let opacity else { return base }
        return base.opacity == 1 ? base.opacity(opacity) : nil
    }

    private static func hex(_ text: String) -> UInt32? {
        guard text.hasPrefix("#"), text.utf8.count == 7, text.dropFirst().allSatisfy(\.isHexDigit) else { return nil }
        return UInt32(text.dropFirst(), radix: 16)
    }

    func fill(_ value: ContractJSON) -> ThemeFill? {
        switch value {
        case .string(let text):
            return color(text).map(ThemeFill.flat)
        case .object(let fields):
            guard case .string(let name)? = fields["axis"], let axis = ThemeFill.Axis(rawValue: name), axis != .flat,
                  case .array(let entries)? = fields["stops"], entries.count >= 2 else { return nil }
            var stops: [ThemeColor] = []
            for entry in entries {
                guard case .string(let text) = entry, let stop = color(text) else { return nil }
                stops.append(stop)
            }
            return ThemeFill(axis: axis, stops: stops)
        default:
            return nil
        }
    }

    /// A fill role the app draws flat: the colour, or a gradient's first stop.
    func flat(_ value: ContractJSON) -> ThemeColor? { fill(value)?.stops.first }

    func shadow(_ value: ContractJSON) -> ThemeShadow? {
        guard case .object(let fields) = value, case .number(let opacity)? = fields["opacity"],
              case .number(let radius)? = fields["radius"], case .number(let y)? = fields["y"],
              (0...1).contains(opacity), radius.isFinite, radius >= 0, y.isFinite else { return nil }
        return ThemeShadow(opacity: opacity, radius: radius, y: y)
    }

    /// A type role written out, or the name of one of the file's own type roles.
    func font(_ value: ContractJSON) -> ThemeFont? {
        if case .string(let name) = value {
            guard let role = types[name], case .object = role else { return nil }
            return font(role)
        }
        guard case .object(let fields) = value,
              case .string(let faceName)? = fields["face"], let face = ThemeFont.Face(rawValue: faceName),
              case .number(let size)? = fields["size"], size.isFinite, size > 0,
              case .string(let weightName)? = fields["weight"], let weight = ThemeFont.Weight(rawValue: weightName)
        else { return nil }
        var tracking = 0.0
        if let entry = fields["tracking"] {
            guard case .number(let value) = entry, value.isFinite else { return nil }
            tracking = value
        }
        var uppercase = false
        if let entry = fields["case"] {
            guard entry == .string("upper") else { return nil }
            uppercase = true
        }
        return ThemeFont(face: face, size: size, weight: weight, tracking: tracking, uppercase: uppercase)
    }
}
