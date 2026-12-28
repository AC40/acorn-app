import AcornBlob
import AcornKit
import SwiftUI

extension AcornTheme {
    public static func useShared(_ space: SharedSpace = .current) {
        current = space.settings.theme.flatMap(AcornTheme.init(rawValue:)) ?? .acorn
    }

    #if os(macOS)
    public static func useSharedTextSize(_ space: SharedSpace = .current) -> CGSize {
        TextScale.current = CGFloat(TextScale.valid(space.settings.textScale)) / 100
        return shareSheetSize
    }

    static var shareSheetSize: CGSize { CGSize(width: max(400, textScaled(420)), height: min(680, max(500, textScaled(520)))) }
    #endif
}

extension View {
    public func sharedAppearance(_ space: SharedSpace = .current) -> some View {
        preferredColorScheme(AppearanceMode.shared(space))
    }
}

extension AppearanceMode {
    static func shared(_ space: SharedSpace) -> ColorScheme? { space.settings.appearance.flatMap(AppearanceMode.init(rawValue:))?.colorScheme }
    public static var shared: ColorScheme? { shared(.current) }
}

#if canImport(UIKit)
extension Color {
    public func fixed(_ side: ColorScheme) -> Color {
        Color(uiColor: UIColor(self).resolvedColor(with: UITraitCollection(userInterfaceStyle: side == .dark ? .dark : .light)))
    }
}
#endif
