import AcornKit
import SwiftUI

extension EnvironmentValues {
    @Entry var onPaper = false
}

@Observable
final class PageButtonsContext {
    let store: PageActionStore
    let readOnly: Bool
    var asking: PageAction?
    private(set) var pressing: Set<String> = []
    @ObservationIgnored private var answer: ((Bool) -> Void)?
    @ObservationIgnored let bridge = PageBridgeHost()

    init(pageId: String, store: AcornStore, readOnly: Bool = false) {
        self.store = PageActionStore(pageId: pageId, store: store)
        self.readOnly = readOnly
        bridge.session = PageBridgeSession(store: self.store) { [weak self] action in await self?.agree(action) ?? false }
    }

    func press(_ action: PageAction) {
        guard !readOnly, !pressing.contains(action.key) else { return }
        Task {
            if !action.confirmed { guard await agree(action) else { return } }
            pressing.insert(action.key)
            defer { pressing.remove(action.key) }
            do {
                try await store.press(action, confirm: !action.confirmed)
                Haptics.tap()
            } catch {
                store.notice = PageNotice(.failed, AcornError.from(error).message)
                await store.refresh()
            }
        }
    }

    private func agree(_ action: PageAction) async -> Bool {
        guard asking == nil else { return false }
        return await withCheckedContinuation { c in
            answer = { c.resume(returning: $0) }
            asking = action
        }
    }

    func reply(_ yes: Bool) {
        let a = answer
        answer = nil
        asking = nil
        a?(yes)
    }
}

struct PageButtonsHost: ViewModifier {
    var context: PageButtonsContext?

    func body(content: Content) -> some View {
        content
            .environment(context)
            .overlay(alignment: .bottom) {
                if let context, let n = context.store.notice {
                    PageNoticeBar(notice: n) { if context.store.notice == n { context.store.notice = nil } }
                        .id(n.id)
                        .padding(.horizontal, 16).padding(.bottom, 18)
                        .transition(.riseFromBelow)
                }
            }
            .animation(Motion.standard, value: context?.store.notice)
            .alert(context?.asking.map { "\($0.label)?" } ?? "", isPresented: Binding(get: { context?.asking != nil }, set: { if !$0 { context?.reply(false) } }),
                   presenting: context?.asking) { _ in
                Button("Go Ahead") { context?.reply(true) }
                Button("Cancel", role: .cancel) { context?.reply(false) }
            } message: { a in
                Text(a.does + "\n\n" + String(localized: "Acorn asks only the first time."))
            }
            .onDisappear { context?.store.stop() }
    }
}

struct PageNoticeBar: View {
    var notice: PageNotice
    var close: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: notice.kind == .info ? "info.circle" : "exclamationmark.triangle")
                .foregroundStyle(notice.kind == .info ? AcornColor.inkSecondary : AcornColor.rust).accessibilityHidden(true)
            Text(notice.text).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            Button(action: close) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22)).accessibilityLabel("Close message")
        }
        .padding(.leading, 14).padding(.trailing, 8).padding(.vertical, 8)
        .acornFloating(radius: Radius.l)
        .frame(maxWidth: 520)
        .accessibilityElement(children: .contain)
        .task {
            Speak.now(notice.text)
            guard notice.kind == .info else { return }
            try? await Task.sleep(for: .seconds(7))
            if !Task.isCancelled { close() }
        }
    }
}
