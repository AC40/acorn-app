import SwiftUI

/// The text size the user chose on the Mac (⌘+ and ⌘−). macOS has no
/// Dynamic Type for apps, so Acorn scales its fonts itself. On the iPhone the
/// system does it and the factor here is always 1.
///
/// It lives in this small package because every module that draws text uses
/// it. Each of them has a `Font.system(size:)` of its own that goes through
/// `font(size:weight:design:)`, so code just writes `.system(size: 13)` and
/// follows the setting.
nonisolated public enum TextScale {
    public static let key = "textScale"
    /// Per cent. 100 is the size the app is drawn for.
    public static let steps = [85, 92, 100, 110, 120, 135, 150]

    /// The factor that fonts and `textScaled` use. Read while a view is
    /// drawn; the root view builds its content again when it changes.
    nonisolated(unsafe) public static var current: CGFloat = CGFloat(stored) / 100

    public static var stored: Int { valid(UserDefaults.standard.object(forKey: key) as? Int) }

    /// The nearest step; 100 without a value.
    public static func valid(_ percent: Int?) -> Int {
        guard let percent else { return 100 }
        return steps.min { abs($0 - percent) < abs($1 - percent) } ?? 100
    }

    /// The next larger or smaller step; nil at the end.
    public static func step(from percent: Int, by delta: Int) -> Int? {
        guard let i = steps.firstIndex(of: valid(percent)), steps.indices.contains(i + delta) else { return nil }
        return steps[i + delta]
    }

    /// Whole half points, so that text stays sharp.
    public static func points(_ size: CGFloat) -> CGFloat {
        current == 1 ? size : (size * current * 2).rounded() / 2
    }

    public static func font(size: CGFloat, weight: Font.Weight?, design: Font.Design?) -> Font {
        .system(size: points(size), weight: weight, design: design)
    }
}

/// A height or width that belongs to text (a row, a label column): it grows
/// with the text size.
nonisolated public func textScaled(_ length: CGFloat) -> CGFloat {
    TextScale.current == 1 ? length : (length * TextScale.current).rounded()
}
