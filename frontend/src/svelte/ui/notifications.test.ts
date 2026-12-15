import assert from 'node:assert/strict'
import { test } from 'node:test'
import { hidePopoverLayer, promotePopoverLayer } from './popover-layer'

function fakePopover() {
    let open = false
    const calls: string[] = []
    return {
        calls,
        get isOpen() {
            return open
        },
        matches(selector: string) {
            return selector === ':popover-open' && open
        },
        showPopover() {
            calls.push('show')
            open = true
        },
        hidePopover() {
            calls.push('hide')
            open = false
        }
    }
}

void test('promotePopoverLayer opens and re-promotes notifications above modal dialogs', () => {
    const layer = fakePopover()

    promotePopoverLayer(layer)
    assert.equal(layer.isOpen, true)
    assert.deepEqual(layer.calls, ['show'])

    // A modal dialog may open after the first toast; promoting again re-stacks
    // the notification popover at the top of the browser Top Layer.
    promotePopoverLayer(layer)
    assert.equal(layer.isOpen, true)
    assert.deepEqual(layer.calls, ['show', 'hide', 'show'])

    hidePopoverLayer(layer)
    assert.equal(layer.isOpen, false)
    assert.deepEqual(layer.calls, ['show', 'hide', 'show', 'hide'])

    // Hiding an already closed layer is a no-op.
    hidePopoverLayer(layer)
    assert.deepEqual(layer.calls, ['show', 'hide', 'show', 'hide'])
})
