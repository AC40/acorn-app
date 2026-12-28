import SwiftUI

struct NoticeToast: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        ZStack {
            if let notice = app.notice {
                Label(notice.text, systemImage: notice.symbol)
                    .font(.acornCallout.weight(.medium))
                    .foregroundStyle(AcornColor.ink)
                    .padding(.horizontal, 14).padding(.vertical, 8)
                    .acornFloating(in: Capsule())
                    .padding(.bottom, 92)
                    .transition(.asymmetric(insertion: .identity, removal: .opacity))
                    .allowsHitTesting(false)
                    .accessibilityAddTraits(.updatesFrequently)
                    .task(id: notice) {
                        Speak.now(notice.text)
                        try? await Task.sleep(for: .seconds(1.6))
                        if app.notice == notice { app.notice = nil }
                    }
            }
        }
        .animation(Motion.exit, value: app.notice)
    }
}
