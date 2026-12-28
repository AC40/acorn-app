import AcornKit
import SwiftUI

extension View {
    func loads(_ load: @escaping @MainActor () async -> Void) -> some View { modifier(Loads(id: 0, load: load)) }

    func loads<ID: Equatable>(id: ID, _ load: @escaping @MainActor () async -> Void) -> some View { modifier(Loads(id: id, load: load)) }
}

private struct Loads<ID: Equatable>: ViewModifier {
    @Environment(AcornStore.self) private var store: AcornStore?
    var id: ID
    var load: @MainActor () async -> Void
    @State private var faults = ConnectionFaults()
    @State private var again = 0

    private struct Run: Equatable {
        var id: ID
        var again: Int
    }

    func body(content: Content) -> some View {
        content
            .task(id: Run(id: id, again: again)) {
                faults.forget()
                await ConnectionFaults.$current.withValue(faults) { await load() }
            }
            .onChange(of: store?.streamState == .connected) { was, now in
                if !was, now, faults.seen { again += 1 }
            }
    }
}
