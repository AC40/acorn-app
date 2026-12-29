import AppKit
import ObjectiveC

@MainActor enum ReduceMotion {
    static var isOn = false {
        didSet {
            guard let method = class_getInstanceMethod(NSWorkspace.self, #selector(getter: NSWorkspace.accessibilityDisplayShouldReduceMotion)) else { return }
            let answer = isOn
            let block: @convention(block) (AnyObject) -> Bool = { _ in answer }
            method_setImplementation(method, imp_implementationWithBlock(block))
        }
    }
}
