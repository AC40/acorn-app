import SwiftUI

/// One line that offers something, with its button.
struct HintRow: View {
    var symbol: String
    var title: String
    var message: String
    var action: String
    var tint = AcornColor.plum
    var run: () -> Void
    @State private var narrow = false

    var body: some View {
        let layout = narrow ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10)) : AnyLayout(HStackLayout(spacing: 12))
        layout {
            HStack(alignment: .top, spacing: 12) {
                SymbolTile(symbol, tint: tint, size: 30)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(message).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            Button(action, action: run).buttonStyle(.acornSecondary(small: true)).fixedSize().padding(.leading, narrow ? 42 : 0)
        }
        .groupRow(vertical: 12)
        .acornGroup()
        .onGeometryChange(for: Bool.self) { $0.size.width < 430 } action: { narrow = $0 }
    }
}
