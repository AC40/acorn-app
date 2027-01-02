import AppKit
import ObjectiveC

@MainActor enum SystemLook {
    static func pretend(_ setting: Selector, _ on: Bool) {
        guard let method = class_getInstanceMethod(NSWorkspace.self, setting) else { return }
        let block: @convention(block) (AnyObject) -> Bool = { _ in on }
        method_setImplementation(method, imp_implementationWithBlock(block))
        NSWorkspace.shared.notificationCenter.post(name: NSWorkspace.accessibilityDisplayOptionsDidChangeNotification, object: NSWorkspace.shared)
    }
}
