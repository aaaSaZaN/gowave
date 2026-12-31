import assert from 'node:assert/strict'
import { test } from 'node:test'
import { sourceUsage, targets } from './profile-usage'

test('source cards count unique nodes and protect links missing from the profile list', () => {
    const bindings = new Map([
        ['a', { templateUuid: 'shared', variablesUuid: 'vars' }],
        ['b', { templateUuid: 'shared', variablesUuid: null }],
        ['c', { templateUuid: 'linked', variablesUuid: 'vars' }]
    ])
    const profiles = [
        { uuid: 'a', nodes: [{ uuid: 'x' }, { uuid: 'x' }] },
        { uuid: 'b', nodes: [{ uuid: 'x' }, { uuid: 'y' }] }
    ]
    const templates = sourceUsage('template', bindings, profiles)
    assert.deepEqual(templates.get('shared'), { profiles: 2, nodes: new Set(['x', 'y']) })
    assert.deepEqual(templates.get('linked'), { profiles: 1, nodes: new Set() })
    assert.deepEqual(sourceUsage('variables', bindings, profiles).get('vars'), {
        profiles: 2,
        nodes: new Set(['x'])
    })
})

test('deployment uses the first selected assignment and counts disabled nodes separately', () => {
    const active = { uuid: 'a', name: 'A', selected: true, disabled: false }
    const disabled = { ...active, uuid: 'b', name: 'B', disabled: true }
    const list = targets([
        { name: 'First', nodes: [{ ...active, selected: false }, disabled] },
        { name: 'Second', nodes: [active, disabled] },
        { name: 'Third', nodes: [active, { ...active, uuid: 'c', selected: false }] }
    ])
    assert.deepEqual(list, [
        { ...disabled, profile: 'First' },
        { ...active, profile: 'Second' }
    ])
    assert.deepEqual(targets([]), [])
})
