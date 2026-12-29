import AcornKit
import SwiftUI

struct PageBlockView: View {
    var code: String

    var body: some View {
        switch PageBlock.parse(code) {
        case .buttons(let list): PageButtonsView(buttons: list)
        case .invalid(let why): PageNote(symbol: "puzzlepiece.extension", text: why)
        }
    }
}

struct PageNote: View {
    var symbol: String
    var text: String

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: symbol).foregroundStyle(AcornColor.inkTertiary).accessibilityHidden(true)
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 8)
        }
        .padding(12)
        .acornSurface(radius: Radius.m)
    }
}
