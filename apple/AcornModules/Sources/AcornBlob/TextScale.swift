import SwiftUI

nonisolated public enum TextScale {
    public static let key = "textScale"
    public static let steps = [85, 92, 100, 110, 120, 135, 150]

    nonisolated(unsafe) public static var current: CGFloat = CGFloat(stored) / 100

    public static var stored: Int { valid(UserDefaults.standard.object(forKey: key) as? Int) }

    public static func valid(_ percent: Int?) -> Int {
        guard let percent else { return 100 }
        return steps.min { abs($0 - percent) < abs($1 - percent) } ?? 100
    }

    public static func step(from percent: Int, by delta: Int) -> Int? {
        guard let i = steps.firstIndex(of: valid(percent)), steps.indices.contains(i + delta) else { return nil }
        return steps[i + delta]
    }

    public static func points(_ size: CGFloat) -> CGFloat {
        current == 1 ? size : (size * current * 2).rounded() / 2
    }

    public static func font(size: CGFloat, weight: Font.Weight?, design: Font.Design?) -> Font {
        .system(size: points(size), weight: weight, design: design)
    }
}

nonisolated public func textScaled(_ length: CGFloat) -> CGFloat {
    TextScale.current == 1 ? length : (length * TextScale.current).rounded()
}
