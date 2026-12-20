import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import {
    collectThemes,
    contrast,
    editPalette,
    groups,
    importTheme,
    ink,
    normalizeHex,
    paletteColors,
    paletteKey,
    paletteProperties,
    presets,
    readable,
    readPalettes,
    selectTheme,
    type ThemeFile
} from './palette'

test('palette HEX fields accept short and long RGB values but never CSS or partial colors', () => {
    assert.equal(normalizeHex('  #1aF '), '#11aaff')
    assert.equal(normalizeHex('Ff00Cc'), '#ff00cc')
    assert.equal(normalizeHex('000'), '#000000')
    assert.equal(normalizeHex('#abcdef'), '#abcdef')
    for (const raw of [
        '',
        '#',
        '#12',
        '#1234',
        '#abcde',
        'abcdef00',
        '#XYZ',
        '##123',
        '1 23',
        'red',
        'var(--x)',
        '#fff;display:none'
    ]) {
        assert.equal(normalizeHex(raw), undefined, raw)
    }
})

test('an absent, corrupt or inaccessible palette store leaves both original schemes intact', () => {
    for (const getItem of [
        () => null,
        () => '{',
        () => 'null',
        () => '{"dark":42,"light":false}',
        () => {
            throw new Error('Storage disabled')
        }
    ]) {
        const palettes = readPalettes({ getItem })
        for (const mode of ['dark', 'light'] as const) {
            assert.deepEqual(palettes[mode], { preset: 'gowave', colors: {} })
            assert.deepEqual(paletteProperties(mode, palettes[mode]), {})
        }
    }
})

test('stored colors use an allowlist and one malformed scheme does not reset the other', () => {
    const light = { preset: 'sakura', colors: { cyan: '#112233', card: '#fefefe' } }
    for (const colors of [
        { text: 'url(https://example.org)' },
        { '--property': '#bada55' },
        { cyan: 123 },
        { constructor: '#fabada' }
    ]) {
        const restored = readPalettes({
            getItem(key) {
                assert.equal(key, paletteKey)
                return JSON.stringify({ dark: { preset: 'unknown', colors }, light })
            }
        })
        assert.deepEqual(restored.dark, { preset: 'gowave', colors: {} })
        assert.deepEqual(restored.light, light)
    }
})

test('each preset supplies editable RGB colors and legible text in both modes', () => {
    for (const scheme of ['dark', 'light'] as const) {
        for (const preset of presets) {
            const colors = paletteColors(scheme, { preset, colors: {} })
            for (const key of Object.values(groups).flat()) {
                assert.equal(normalizeHex(colors[key]), colors[key], `${scheme} ${preset} ${key}`)
            }
            for (const surface of [colors.background, colors.card, colors.input]) {
                assert.ok(contrast(colors.text, surface) >= 4.5)
            }
            assert.ok(contrast(colors.heading, colors.header) >= 4.5)
            assert.ok(contrast(ink(colors.primary), colors.primary) >= 4.5)
        }
    }
})

test('a custom accent updates related colors without recoloring statuses or losing the selected HEX', () => {
    const vars = paletteProperties('dark', { preset: 'gowave', colors: { cyan: '#fef067' } })
    assert.equal(vars['--mantine-color-cyan-6'], '#fef067')
    assert.equal(vars['--mantine-color-cyan-filled'], '#fef067')
    assert.equal(vars['--mantine-primary-color-contrast'], '#000000')
    assert.equal(vars['--mantine-color-cyan-light'], 'rgba(254, 240, 103, 0.15)')
    assert.equal(vars['--mantine-color-teal-6'], undefined)
    assert.equal(vars['--mantine-color-red-filled'], undefined)
    assert.equal(vars['--mantine-color-body'], undefined)
})

test('light presets keep status labels legible without replacing default status fills', () => {
    for (const preset of presets) {
        if (preset === 'gowave') continue
        const palette = { preset, colors: {} }
        const { card } = paletteColors('light', palette)
        const vars = paletteProperties('light', palette)
        for (const tone of ['red', 'teal', 'yellow', 'orange']) {
            const label = vars[`--mantine-color-${tone}-4`]
            assert.ok(label && contrast(label, card) >= 4.5, `${preset} ${tone}`)
            assert.equal(vars[`--mantine-color-${tone}-filled`], undefined)
        }
    }
})

test('the palette stays reachable through header and menu after an all-white edit', () => {
    const vars = paletteProperties('dark', {
        preset: 'gowave',
        colors: {
            control: '#ffffff',
            header: '#ffffff',
            text: '#ffffff',
            heading: '#ffffff'
        }
    })
    for (const key of ['--gw-header-ink', '--gw-menu-ink']) {
        const color = vars[key]
        assert.ok(color && contrast(color, '#ffffff') >= 4.5, key)
    }
})

test('role overrides take precedence over a preset, including separate buttons, links and navigation', () => {
    const vars = paletteProperties('light', {
        preset: 'nord',
        colors: {
            background: '#fffabc',
            header: '#fedbca',
            link: '#112233',
            primary: '#000000',
            red: '#f90023'
        }
    })
    assert.equal(vars['--mantine-color-body'], '#fffabc')
    assert.equal(vars['--gw-header-bg'], '#fedbca')
    assert.equal(vars['--gw-link'], '#112233')
    assert.equal(vars['--mantine-color-red-filled'], '#f90023')
    assert.equal(vars['--mantine-color-cyan-filled'], '#000000')
    assert.equal(vars['--mantine-primary-color-contrast'], '#ffffff')
    assert.notEqual(vars['--mantine-color-cyan-6'], '#000000')
    const button = paletteProperties('dark', { preset: 'gowave', colors: { primary: '#ffffff' } })
    assert.equal(button['--mantine-color-cyan-filled'], '#ffffff')
    assert.equal(button['--mantine-color-cyan-6'], undefined)
})

test('light, dark and midtone color extremes retain contrasting controls', () => {
    for (const color of ['#000000', '#ffffff', '#777777', '#767676', '#fff900', '#0044bb']) {
        assert.ok(contrast(color, ink(color)) >= 4.5)
        assert.ok(contrast(color, readable(color, color)) >= 4.5)
    }
})

test('every editable color survives storage and has an exact CSS value in both schemes', () => {
    const keys = ['cyan', ...Object.values(groups).flat()] as const
    for (const scheme of ['dark', 'light'] as const) {
        for (const key of keys) {
            const colors = { [key]: '#a42e91' }
            const palette = readPalettes({
                getItem: () => JSON.stringify({ [scheme]: { preset: 'gowave', colors } })
            })[scheme]
            assert.equal(paletteColors(scheme, palette)[key], '#a42e91', key)
            assert.ok(Object.values(paletteProperties(scheme, palette)).includes('#a42e91'), key)
        }
    }
})

test('overrides can separate dialogs, fields, primary text and JSON from the base palette', () => {
    const colors = {
        background: '#112233',
        dialog: '#123456',
        control: '#181818',
        input: '#222222',
        primary: '#eeffff',
        primaryText: '#123142',
        jsonString: '#b0a090',
        jsonNull: '#fa1011'
    }
    const vars = paletteProperties('dark', { preset: 'midnight', colors })
    assert.equal(vars['--gw-dialog-bg'], colors.dialog)
    assert.equal(vars['--mantine-color-default'], colors.control)
    assert.equal(vars['--gw-input-background'], colors.input)
    assert.equal(vars['--mantine-color-cyan-contrast'], colors.primaryText)
    assert.equal(vars['--gw-json-string'], colors.jsonString)
    assert.equal(vars['--gw-json-null-bg'], 'rgba(250, 16, 17, 0.14)')
    assert.equal(vars['--gw-json-purple'], undefined)
    assert.equal(vars['--gw-json-bg'], undefined)
})

const sampleTheme: ThemeFile = {
    version: 1,
    name: 'Полярное сияние',
    author: '@user',
    scheme: 'dark',
    preset: 'midnight',
    colors: { cyan: '#54e2c3', snowfall: '#d3f0ff' }
}

test('theme exchange preserves attribution, accent and other custom colors in a single scheme', () => {
    const file = importTheme(JSON.stringify(sampleTheme), [])
    assert.deepEqual(file, sampleTheme)
    const previous = readPalettes({ getItem: () => null })
    const state = selectTheme({ ...previous, themes: [file] }, file)
    const edited = editPalette(state, 'dark', { ...file.colors, cyan: '#ff2233' })
    const restored = readPalettes({ getItem: () => JSON.stringify(edited) })
    assert.deepEqual(restored.themes, [{ ...file, colors: { ...file.colors, cyan: '#ff2233' } }])
    assert.equal(restored.dark.colors.cyan, '#ff2233')
    assert.deepEqual(restored.light, previous.light)
    assert.equal(state.dark.colors.cyan, '#54e2c3')
})

test('import rejects untrusted CSS, unsupported formats and invalid metadata', () => {
    for (const patch of [
        { version: 2 },
        { scheme: 'auto' },
        { preset: 'arbitrary' },
        { name: '  ' },
        { author: 'x'.repeat(65) },
        { name: 'bad\u202efile' },
        { author: 'a\nb' },
        { colors: { background: 'url(https://example.org)' } },
        { colors: { css: '#aa00aa' } },
        { colors: { cyan: '#11223344' } },
        { extra: 'not theme data' }
    ])
        assert.throws(() => importTheme(JSON.stringify({ ...sampleTheme, ...patch }), []))
    for (const text of ['null', '{', '[]', '{}']) assert.throws(() => importTheme(text, []))
})

test('import disambiguates names within a mode and damaged entries do not hide other themes', () => {
    const file = { ...sampleTheme, name: 'a'.repeat(64) }
    const light = { ...file, scheme: 'light' as const }
    const text = JSON.stringify(file)
    assert.deepEqual(importTheme(text, [light]), file)
    const second = importTheme(text, [file])
    assert.ok(second.name.endsWith(' (2)'))
    assert.equal(second.name.length, 64)
    const third = importTheme(text, [file, second])
    assert.ok(third.name.endsWith(' (3)'))
    const restored = readPalettes({
        getItem: () => JSON.stringify({ themes: [file, {}, light, file, second, third] })
    })
    assert.deepEqual(restored.themes, [file, light, second, third])
})

test('editing a community theme never replaces a local theme of the same name', () => {
    const state = readPalettes({ getItem: () => JSON.stringify({ themes: [sampleTheme] }) })
    const active = selectTheme(state, { ...sampleTheme, author: 'Community' }, true)
    const edited = editPalette(active, 'dark', { cyan: '#223344' })
    assert.deepEqual(edited.themes, [sampleTheme])
    assert.equal(edited.dark.selected, undefined)
    assert.equal(edited.dark.colors.cyan, '#223344')
})

test('all bundled community themes are valid, distinct and small enough to share', () => {
    const directory = join(import.meta.dirname, 'themes')
    const files = readdirSync(directory)
        .filter((name) => name.endsWith('.json'))
        .map((name) => {
            const text = readFileSync(join(directory, name), 'utf8')
            assert.ok(Buffer.byteLength(text) <= 16384, name)
            return importTheme(text, [])
        })
    assert.deepEqual(collectThemes(files), files)
})
