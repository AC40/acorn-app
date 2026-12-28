import AcornTangram
import SwiftUI

nonisolated enum AppIconChoice: String, CaseIterable, Identifiable, Sendable {
    case acorn, quiet, glass, acornDark, quietDark, glassDark

    var id: String { rawValue }
    var theme: AcornTheme {
        switch self {
        case .acorn, .acornDark: .acorn
        case .quiet, .quietDark: .quiet
        case .glass, .glassDark: .glass
        }
    }
    var isDark: Bool { self == .acornDark || self == .quietDark || self == .glassDark }
    var title: String { isDark ? String(localized: "\(theme.title) Dark") : theme.title }

    var assetName: String? { self == .acorn ? nil : "AppIcon-\(rawValue)" }

    init(assetName: String?) { self = Self.allCases.first { $0.assetName == assetName } ?? .acorn }

    var tile: (colors: [Color], start: UnitPoint, end: UnitPoint, shine: Color) {
        switch self {
        case .acorn: ([.rgb(0xFFF4E2), .rgb(0xF7D9B0)], .top, .bottom, .white.opacity(0.75))
        case .acornDark: ([.rgb(0x40322A), .rgb(0x17120F)], .top, .bottom, .rgb(0xE0965A).opacity(0.26))
        case .quiet: ([.rgb(0xFAFAF8), .rgb(0xD9D9D5)], .top, .bottom, .white.opacity(0.75))
        case .quietDark: ([.rgb(0x363636), .rgb(0x121212)], .top, .bottom, .white.opacity(0.12))
        case .glass: ([.rgb(0xC3DAFB), .rgb(0xE9EDF8), .rgb(0xF6D3E5)], .topLeading, .bottomTrailing, .white.opacity(0.7))
        case .glassDark: ([.rgb(0x25385E), .rgb(0x171A24), .rgb(0x44293A)], .topLeading, .bottomTrailing, .rgb(0x7CB6FF).opacity(0.22))
        }
    }

    var mark: TangramLook {
        let colors: [String] = switch self {
        case .acorn, .acornDark: ["#E8A061", "#A9592B", "#F6D7AE"]
        case .quiet: ["#8F8F8B", "#4A4A48", "#D2D2CE"]
        case .quietDark: ["#B2B2AE", "#747471", "#EAEAE6"]
        case .glass, .glassDark: ["#76AEF7", "#3A6FDC", "#D3E5FF"]
        }
        return TangramLook(shape: .acorn, colors: colors.compactMap(TangramColor.init(hex:)), seed: 2)
    }
}

@MainActor @Observable public final class AppIconSetting {
    public static let shared = AppIconSetting()
    static let key = "appIcon"

    private(set) var current: AppIconChoice

    private init() {
        #if os(macOS)
        current = AppIconChoice(rawValue: UserDefaults.standard.string(forKey: Self.key) ?? "") ?? .acorn
        #else
        current = AppIconChoice(assetName: UIApplication.shared.alternateIconName)
        #endif
    }

    func choose(_ choice: AppIconChoice) async throws {
        guard choice != current else { return }
        #if os(macOS)
        current = choice
        UserDefaults.standard.set(choice.rawValue, forKey: Self.key)
        apply()
        #else
        current = choice
        do { try await UIApplication.shared.setAlternateIconName(choice.assetName) } catch {
            current = AppIconChoice(assetName: UIApplication.shared.alternateIconName)
            throw error
        }
        #endif
    }

    #if os(macOS)
    public func apply() {
        guard current != .acorn else {
            NSApplication.shared.applicationIconImage = nil
            return
        }
        let side = 512.0
        let renderer = ImageRenderer(content: AcornAppIcon(style: .macOS, choice: current).frame(width: side, height: side))
        renderer.scale = 2
        if let image = renderer.nsImage { NSApplication.shared.applicationIconImage = image }
    }
    #endif
}

struct AppIconPicker: View {
    #if os(macOS)
    static let note = String(localized: "Shown in the Dock while Acorn is running.")
    private let columns = 6
    #else
    static let note = String(localized: "Top row adapts to Home Screen appearance; bottom row is always dark.")
    private let columns = 3
    #endif
    private var setting: AppIconSetting { .shared }
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: Space.s, alignment: .top), count: columns), spacing: Space.l) {
                ForEach(AppIconChoice.allCases) { button($0) }
            }
            if let error { ErrorMessageView(error) }
        }
    }

    private func choose(_ choice: AppIconChoice) {
        error = nil
        Task { do { try await setting.choose(choice) } catch { self.error = AcornError.from(error) } }
    }

    private func button(_ choice: AppIconChoice) -> some View {
        let selected = setting.current == choice
        return Button { choose(choice) } label: {
            VStack(spacing: 6) {
                AcornAppIcon(style: .iOS, choice: choice)
                    .frame(width: 60, height: 60)
                    .clipShape(RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
                    .acornOutline(radius: Radius.l, stroke: AcornColor.hairline)
                    .padding(4)
                    .acornOutline(radius: Radius.panel, stroke: selected ? AcornColor.accent : .clear, lineWidth: 2)
                Text(choice.title)
                    .font(.acornCaption.weight(selected ? .semibold : .regular))
                    .foregroundStyle(selected ? AcornColor.ink : AcornColor.inkSecondary)
                    .multilineTextAlignment(.center)
            }
            .frame(maxWidth: .infinity)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(choice.title)
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .accessibilityIdentifier("settings.appIcon.\(choice.rawValue)")
    }
}
