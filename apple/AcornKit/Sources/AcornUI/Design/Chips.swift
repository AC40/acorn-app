import AcornBlob
import AcornKit
import SwiftUI

/// A rounded chip, used for brain, model and option pickers.
struct Chip: View {
    var title: String
    var icon: String?
    var tint: Color?
    var isOn: Bool
    /// An answer to choose: all of its text shows, on more lines when it is long.
    var wraps: Bool

    init(_ title: String, icon: String? = nil, tint: Color? = nil, isOn: Bool = false, wraps: Bool = false) {
        self.wraps = wraps
        self.title = title
        self.icon = icon
        self.tint = tint
        self.isOn = isOn
    }

    var body: some View {
        let content = HStack(alignment: wraps ? .firstTextBaseline : .center, spacing: 5) {
            if let icon { Image(systemName: icon).font(.system(size: 10.5, weight: .semibold)) }
            Text(title).font(.acornCaption.weight(.medium)).lineLimit(wraps ? nil : 1).multilineTextAlignment(.leading)
                .fixedSize(horizontal: false, vertical: wraps)
        }
        .padding(.horizontal, 9).padding(.vertical, 4.5)
        .foregroundStyle(isOn ? AcornColor.accent : (tint ?? AcornColor.inkSecondary))
        let fill = isOn ? AcornColor.accentSoft : AcornColor.control, stroke = isOn ? AcornColor.accent.opacity(0.35) : AcornColor.hairline
        // One line high it is a pill; higher, a box with round corners.
        if wraps { content.acornSurface(fill, radius: 12, stroke: stroke) } else { content.acornPill(fill, stroke: stroke) }
    }
}

/// The arrow at the end of a row that opens a page.
struct RowChevron: View {
    var body: some View {
        Image(systemName: "chevron.right").font(.system(size: 10.5, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            .accessibilityHidden(true)
    }
}

/// The two arrows of a control that opens a list of choices.
struct PopUpChevron: View {
    var body: some View {
        Image(systemName: "chevron.up.chevron.down").font(.system(size: 8, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            .accessibilityHidden(true)
    }
}

/// Shows a keyboard shortcut like ⌘K.
struct KeyCap: View {
    var keys: String
    /// Darker, for a page where the keys are what the reader came for.
    var prominent: Bool
    init(_ keys: String, prominent: Bool = false) {
        self.keys = keys
        self.prominent = prominent
    }
    var body: some View {
        // Without the selector iOS draws the return key as an emoji.
        Text(keys.replacingOccurrences(of: "↩", with: "↩\u{FE0E}"))
            .font(.system(size: prominent ? 11.5 : 10.5, weight: .medium, design: .rounded))
            .foregroundStyle(prominent ? AcornColor.inkSecondary : AcornColor.inkTertiary)
            .padding(.horizontal, 5).padding(.vertical, 1.5)
            .acornSurface(AcornColor.control, radius: Radius.xs)
    }
}

/// A count badge.
struct CountBadge: View {
    /// What the count means. It decides the fill and the text that reads on it.
    enum Kind {
        /// Something new.
        case news
        /// Something waits for an answer.
        case waiting
        /// New, but muted.
        case quiet
    }

    enum Size {
        /// Beside one line of text.
        case small
        /// In the chat list of the iPhone.
        case large

        @MainActor var height: CGFloat { textScaled(self == .small ? 17 : 22) }
    }

    var count: Int
    var kind: Kind
    var size: Size
    init(_ count: Int, _ kind: Kind = .news, size: Size = .small) {
        self.count = count
        self.kind = kind
        self.size = size
    }

    private var fill: Color {
        switch kind {
        case .news: AcornColor.accent
        case .waiting: AcornColor.amber
        case .quiet: AcornColor.inkTertiary
        }
    }

    var body: some View {
        if count > 0 {
            Text(count > 99 ? "99+" : "\(count)")
                .font(size == .small ? .system(size: 10.5, weight: .bold, design: .rounded).monospacedDigit() : .system(.footnote, design: .rounded).weight(.semibold))
                .foregroundStyle(kind == .news ? AcornColor.onAccent : kind == .waiting ? AcornColor.onTint : .white)
                .padding(.horizontal, size == .small ? 5.5 : 7).frame(minWidth: size.height, minHeight: size.height)
                .background(fill, in: Capsule())
        }
    }
}

/// A risk badge for approvals.
struct RiskBadge: View {
    var risk: Risk
    init(_ risk: Risk) { self.risk = risk }
    var body: some View {
        let (label, color): (String, Color) = switch risk {
        case .low: (String(localized: "Low risk"), AcornColor.moss)
        case .medium: (String(localized: "Medium risk"), AcornColor.amber)
        case .high: (String(localized: "High risk"), AcornColor.rust)
        }
        Text(label)
            .font(.acornMicro)
            .foregroundStyle(color)
            .padding(.horizontal, 6).padding(.vertical, 2)
            .background(color.opacity(0.12), in: Capsule())
    }
}

/// On a row: a bot made this, not you.
struct MadeByBotMark: View {
    var body: some View {
        Image(systemName: "sparkle").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
            .help("Made by a bot")
            .accessibilityLabel("Made by a bot")
    }
}

/// A symbol on a softly tinted tile: what a row or a card starts with. 28
/// points in lists and cards, 24 in dense lists, 22 for a tool call.
struct SymbolTile: View {
    var symbol: String
    var tint: Color
    var size: CGFloat
    /// Another ground than the soft tint (plain things stand on grey).
    var ground: Color?
    init(_ symbol: String, tint: Color, size: CGFloat = 28, ground: Color? = nil) {
        self.symbol = symbol
        self.tint = tint
        self.size = size
        self.ground = ground
    }

    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.46, weight: .semibold))
            .foregroundStyle(tint)
            .frame(width: textScaled(size), height: textScaled(size))
            .background(ground ?? tint.opacity(0.13), in: RoundedRectangle(cornerRadius: textScaled(size) * 0.27, style: .continuous))
            .accessibilityHidden(true)
    }
}

/// A white symbol on a small tinted tile, as in the iPhone's Settings.
struct IconTile: View {
    var symbol: String
    var tint: Color
    var size: CGFloat = 30
    var body: some View {
        Image(systemName: symbol)
            .font(.system(size: size * 0.5, weight: .semibold))
            .foregroundStyle(AcornColor.onTint)
            .frame(width: textScaled(size), height: textScaled(size))
            .background(tint.gradient, in: RoundedRectangle(cornerRadius: textScaled(size) * 0.27, style: .continuous))
            .accessibilityHidden(true)
    }
}
