import AcornBlob
import SwiftUI

#if os(macOS)
extension Font {
    nonisolated static func system(size: CGFloat, weight: Font.Weight? = nil, design: Font.Design? = nil) -> Font {
        TextScale.font(size: size, weight: weight, design: design)
    }
}
#endif

nonisolated func textScaled(_ length: CGFloat) -> CGFloat { AcornBlob.textScaled(length) }
