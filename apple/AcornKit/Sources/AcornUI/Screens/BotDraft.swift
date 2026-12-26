import SwiftUI

/// A bot that is not made yet: the fields of New Bot and of the first bot in the setup.
struct BotDraft: Equatable {
    var name = ""
    var role = ""
    var instructions = ""
    var avatar: Avatar {
        didSet { if avatar != oldValue { drawn = true } }
    }
    private(set) var template: BotTemplate?
    /// The user changed the picture.
    private var drawn = false

    init(avatar: Avatar) { self.avatar = avatar }

    var isReady: Bool { !name.isBlank }

    /// Takes a template. It fills only what is empty or came from the template
    /// before: what the user wrote or drew stays.
    mutating func apply(_ t: BotTemplate) {
        if name.isBlank || name == template?.name { name = t.name }
        if role.isBlank || role == template?.role { role = t.role }
        if instructions.isBlank || instructions == template?.instructions { instructions = t.instructions }
        if !drawn || avatar == template?.avatar {
            avatar = t.avatar
            drawn = false
        }
        template = t
    }

    @MainActor func create(in store: AcornStore, brain: Brain?) async throws -> Bot {
        try await store.createBot(BotInput(name: name.trimmingCharacters(in: .whitespaces), role: role, avatar: avatar,
                                           instructions: instructions, brain: brain, permissions: template?.permissions),
                                  routines: template?.suggestedRoutines ?? [])
    }
}

private extension String {
    var isBlank: Bool { allSatisfy(\.isWhitespace) }
}
