import SwiftUI

struct InspectorSection<Content: View>: View {
    var title: String
    var action: (String, () -> Void)?
    var content: Content

    init(_ title: String, action: (String, () -> Void)? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.action = action
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            #if os(iOS)
            header.padding(.horizontal, PageMetrics.labelInset)
            VStack(alignment: .leading, spacing: 10) { content }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(PageMetrics.rowInset)
                .acornGroup()
            #else
            header
            content
            #endif
        }
    }

    private var header: some View {
        HStack {
            Text(title).acornSectionLabel()
            Spacer()
            if let action { Button(action.0, action: action.1).buttonStyle(.acornLink) }
        }
    }
}
