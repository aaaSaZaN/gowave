import assert from 'node:assert/strict'
import { test } from 'node:test'
import { diagnoseXray, xrayMarkers } from './diagnostics'

test('checker paths refer to original snippet references and subsequent array entries', () => {
    const snippets = new Map<string, unknown>([
        ['root', { log: { loglevel: 'bad' } }],
        ['pair', [{ tag: 'one' }, { tag: 'two' }]],
        ['empty', []]
    ])
    const text = JSON.stringify({
        snippets: ['root'],
        outbounds: [{ snippet: 'pair' }, { Protocol: 'bad' }],
        routing: { rules: [{ snippet: 'empty' }, { snippet: 'pair' }] }
    })
    const { issues, error } = diagnoseXray(text, snippets, () =>
        JSON.stringify([
            { path: ['log', 'loglevel'], message: 'Invalid level' },
            { path: ['outbounds', 1, 'tag'], message: 'Duplicate tag' },
            { path: ['outbounds', 2, 'Protocol'], message: 'Unknown protocol' },
            { path: ['routing', 'rules', 0], message: 'Bad rule' }
        ])
    )
    assert.deepEqual(
        issues.map((issue) => issue.path),
        [
            ['snippets', 0],
            ['outbounds', 0, 'snippet'],
            ['outbounds', 1, 'Protocol'],
            ['routing', 'rules', 1, 'snippet']
        ]
    )
    assert.match(error ?? '', /outbounds\.2\.Protocol: Unknown protocol/)
})

test('checker diagnostics preserve mixed case and mark the nearest parent of missing fields', () => {
    const text = '{"LoG":{"Level":42}}'
    const model = {
        getValue: () => text,
        getPositionAt: (offset: number) => ({ lineNumber: 1, column: offset + 1 })
    }
    const markers = xrayMarkers(
        model,
        [
            { path: ['LoG', 'Level'], message: 'Expected string' },
            { path: ['LoG', 'missing'], message: 'Required' }
        ],
        8
    )
    assert.deepEqual(
        markers.map((marker) => text.slice(marker.startColumn - 1, marker.endColumn - 1)),
        ['42', '{"Level":42}']
    )
})

test('syntax errors skip WASM and valid input clears checker diagnostics', () => {
    assert.deepEqual(
        diagnoseXray('{', new Map(), () => assert.fail()),
        { error: 'Invalid JSON.', issues: [] }
    )
    assert.deepEqual(
        diagnoseXray('{}', new Map(), () => '[]'),
        { error: null, issues: [] }
    )
})
