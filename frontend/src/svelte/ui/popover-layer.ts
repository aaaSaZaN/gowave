export type PopoverLayer = {
    matches: (selector: string) => boolean
    showPopover?: () => void
    hidePopover?: () => void
}

export function promotePopoverLayer(element: PopoverLayer | undefined): void {
    if (!element || typeof element.showPopover !== 'function') return
    try {
        if (element.matches(':popover-open') && typeof element.hidePopover === 'function') {
            element.hidePopover()
        }
        element.showPopover()
    } catch {
        // Ignore environments without Popover API support.
    }
}

export function hidePopoverLayer(element: PopoverLayer | undefined): void {
    if (!element || typeof element.hidePopover !== 'function') return
    try {
        if (element.matches(':popover-open')) {
            element.hidePopover()
        }
    } catch {
        // Ignore teardown races or unsupported environments.
    }
}
