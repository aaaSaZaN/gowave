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

// showModal makes the rest of the document inert, even a popover painted above it.
// Keep the single notification layer in the active dialog, including nested drawers.
export function hostNotifications(dialog: HTMLDialogElement): (() => void) | undefined {
    const layer = document.querySelector<HTMLElement>('.notifications[popover]')
    const previous = layer?.parentElement
    if (!layer || !previous) return

    function moveTo(host: HTMLElement, element: HTMLElement): void {
        host.append(element)
        // Removing the dialog closes its popover before Svelte runs the cleanup.
        if (element.childElementCount) promotePopoverLayer(element)
    }

    moveTo(dialog, layer)
    return () => {
        if (layer.parentElement === dialog) {
            moveTo(
                previous.isConnected
                    ? previous
                    : (document.getElementById('root') ?? document.body),
                layer
            )
        }
    }
}
