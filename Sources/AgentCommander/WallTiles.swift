import SwiftUI

// ATOMIC LEVEL: Molecule and organism (coordinator wall, what plugins add to it).
// `wall.tiles` is the Agents plugin's point (plugin platform, item 6.10). A third-party plugin
// contributes a titled figure, optionally bound to a data source of one of its pages and to one
// of its own places. The Agents wall draws each as a tile in its last group, with the shell's
// own type and colour roles; a plugin sends values, never a view.
//
//   WallPluginTile    title over figure and detail; a button when the tile opens a place (molecule)
//   WallPluginTiles   the "From plugins" group: heading, count, up to six tiles (organism)
//
// The tiles follow their sources only while the wall shows. While the service that hosts the
// plugins can't be reached, each figure reads "Offline".

struct WallPluginTile: View {
    @Environment(\.theme) private var theme
    let figure: ContributedFigure
    var isOffline = false
    /// Nil leaves the tile as text.
    var open: (() -> Void)? = nil

    var body: some View {
        if let open, figure.opens != nil {
            Button(action: open) { face(opens: true) }
                .buttonStyle(ShellRowButtonStyle())
                .opensOnReturn(open)
                .help("Open \(figure.title) in \(figure.pluginName)")
                .accessibilityLabel(spoken)
                .accessibilityHint("Opens it on the plugin’s page")
                .accessibilityIdentifier("wall-tile-\(figure.id)")
        } else {
            face(opens: false)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(spoken)
                .accessibilityIdentifier("wall-tile-\(figure.id)")
        }
    }

    private var value: String { isOffline ? ContributionRegistry.offlineFigure : (figure.figure ?? "–") }
    private var spoken: String { "\(figure.title), \(value)" + (figure.detail.map { ", \($0)" } ?? "") + ", from \(figure.pluginName)" }

    private func face(opens: Bool) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Image(systemName: PluginPageText.symbol(figure.symbol, fallback: "puzzlepiece.extension"))
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(.theme(\.color.secondary))
                    .accessibilityHidden(true)
                Text(verbatim: figure.title).themeType(theme.type.sub).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                Spacer(minLength: 4)
                if opens {
                    Image(systemName: "chevron.right").font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(.theme(\.color.secondary))
                        .accessibilityHidden(true)
                }
            }
            Text(verbatim: value).themeType(theme.type.data).monospacedDigit().lineLimit(1)
                .foregroundStyle(.theme(isOffline || figure.tone == .neutral ? \.color.foreground : figure.tone.role))
                .contentTransition(.numericText())
                .animation(theme.motion.animation(theme.motion.standard), value: value)
            Text(verbatim: figure.detail ?? figure.pluginName).themeType(theme.type.sub)
                .foregroundStyle(.theme(\.color.secondary)).lineLimit(1).truncationMode(.tail)
        }
        .padding(.horizontal, Space.s).padding(.vertical, 6)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
}

/// The plugins' tiles in a group frame of their own, last on the wall: after the remote work and
/// the plugins' work lists (`WallContributedBand`). Draws nothing without a tile.
struct WallPluginTiles: View {
    @Environment(\.theme) private var theme
    let figures: [ContributedFigure]
    var isOffline = false
    /// The value each bound figure has now.
    var value: (ContributedFigure) -> ContractPageData? = { _ in nil }
    /// The keyboard focus of the tiles that open a place, each under its own key
    /// (`WallContributionFocus.tile`). A tile that is text takes none.
    var focus: WindowFocusScope? = nil
    /// Where each tile that opens a place reports its frame (`WallContributionFrames`). Nil reports none.
    var frames: WallContributionFrames? = nil
    /// The person pressed a tile that opens one of its plugin's own places.
    var open: (ContributedFigure) -> Void = { _ in }

    var body: some View {
        if !figures.isEmpty {
            VStack(spacing: 0) {
                HStack(spacing: 7) {
                    Image(systemName: "puzzlepiece.extension").font(.system(size: 11))
                        .foregroundStyle(.theme(\.color.secondary))
                        .accessibilityHidden(true)
                    Text("From plugins").themeType(theme.wall.groupTitleType).foregroundStyle(.theme(\.wall.headingInk))
                        .accessibilityAddTraits(.isHeader)
                    Text("\(figures.count)").themeType(theme.wall.groupTitleType).monospacedDigit()
                        .foregroundStyle(.theme(\.color.foreground))
                    if isOffline {
                        Text("The service isn’t answering, so these are not current")
                            .themeType(theme.wall.groupNoteType).foregroundStyle(.theme(\.color.secondary)).lineLimit(1)
                    }
                    Spacer(minLength: Space.s)
                }
                .frame(minHeight: Metric.groupHeaderHeight)
                ThemeRule()
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 168), spacing: 0, alignment: .leading)], alignment: .leading, spacing: 0) {
                    ForEach(figures) { figure in
                        WallPluginTile(figure: figure.resolved(isOffline ? nil : value(figure)), isOffline: isOffline,
                                       open: figure.opens.map { _ in { open(figure) } })
                            .focused(figure.opens == nil ? nil : focus, key: WallContributionFocus.tile(figure.id))
                            .locatesWallContribution(WallContributionFocus.tile(figure.id), in: figure.opens == nil ? nil : frames)
                    }
                }
                .padding(.vertical, 3)
            }
            .wallGroupFrame(bottom: 2)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("From plugins")
        }
    }
}
