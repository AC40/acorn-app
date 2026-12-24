#if os(macOS)
import AcornBlob
import SwiftUI

extension Font {
    /// Stands in for SwiftUI's own `Font.system(size:)` in this module, so
    /// that every font follows the text size of the user (`TextScale`).
    nonisolated static func system(size: CGFloat, weight: Font.Weight? = nil, design: Font.Design? = nil) -> Font {
        TextScale.font(size: size, weight: weight, design: design)
    }
}
#endif
