#if os(macOS)
import AcornBlob
import SwiftUI

extension Font {
    nonisolated static func system(size: CGFloat, weight: Font.Weight? = nil, design: Font.Design? = nil) -> Font {
        TextScale.font(size: size, weight: weight, design: design)
    }
}
#endif
