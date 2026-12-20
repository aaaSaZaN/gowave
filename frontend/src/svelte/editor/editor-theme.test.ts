import assert from 'node:assert/strict'
import { test } from 'node:test'
import { MONACO_LIGHT_THEME_NAME, MONACO_THEME_NAME } from '@shared/constants/monaco-theme'
import type { editor } from 'monaco-editor'
import { importTheme } from '../palette'
import { editorTheme } from './editor-theme'

function registry() {
    const definitions: editor.IStandaloneThemeData[] = []
    return {
        definitions,
        defineTheme(_name: string, definition: editor.IStandaloneThemeData) {
            definitions.push(definition)
        }
    }
}

test('the default palette retains both original Monaco themes', () => {
    const api = registry()
    const original = { preset: 'gowave', colors: {} } as const
    assert.equal(editorTheme(api, 'dark', original), MONACO_THEME_NAME)
    assert.equal(editorTheme(api, 'light', original), MONACO_LIGHT_THEME_NAME)
    assert.equal(api.definitions.length, 0)
})

test('Monaco follows the page background across Sakura previews and ignores unrelated changes', () => {
    const api = registry()
    const sakura = { preset: 'sakura', colors: {} } as const
    const name = editorTheme(api, 'dark', sakura)
    for (const key of ['editor.background', 'editorGutter.background', 'minimap.background']) {
        assert.equal(api.definitions.at(-1)?.colors[key], '#221820')
    }
    assert.equal(editorTheme(api, 'light', sakura), name)
    assert.equal(api.definitions.at(-1)?.colors['editor.background'], '#fff3f7')
    editorTheme(api, 'light', { ...sakura, colors: { snowfall: '#000000' } })
    assert.equal(api.definitions.length, 2)
})

test('imported editor backgrounds take priority and select syntax by actual brightness', () => {
    const api = registry()
    const file = importTheme(
        JSON.stringify({
            version: 1,
            name: 'Paper',
            author: 'XXX',
            preset: 'gowave',
            scheme: 'dark',
            colors: { background: '#112233', editorBackground: '#FEFEEF' }
        }),
        []
    )
    editorTheme(api, file.scheme, file)
    assert.equal(api.definitions.at(-1)?.base, 'vs')
    assert.equal(api.definitions.at(-1)?.colors['editor.background'], '#fefeef')
    editorTheme(api, 'light', { preset: 'gowave', colors: { background: '#112233' } })
    assert.equal(api.definitions.at(-1)?.base, 'vs-dark')
    assert.equal(api.definitions.at(-1)?.colors['editor.background'], '#112233')
})
