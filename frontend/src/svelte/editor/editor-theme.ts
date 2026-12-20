import {
    MONACO_LIGHT_THEME_NAME,
    MONACO_THEME_NAME,
    monacoLightTheme,
    monacoTheme
} from '@shared/constants/monaco-theme'
import type { editor } from 'monaco-editor'
import { ink, type Palette, paletteColors, readable, type Scheme } from '../palette'

// Monaco shares a theme registry across editors. Reuse one slot during live previews.
const customName = 'gowave-palette'
type ThemeRegistry = Pick<typeof editor, 'defineTheme'>
const lastDefinition = new WeakMap<ThemeRegistry, string>()

export function editorTheme(api: ThemeRegistry, scheme: Scheme, palette: Palette): string {
    const { colors, preset } = palette
    if (preset === 'gowave' && !colors.background && !colors.editorBackground && !colors.cyan) {
        return scheme === 'light' ? MONACO_LIGHT_THEME_NAME : MONACO_THEME_NAME
    }

    const {
        editorBackground: bg,
        text,
        muted,
        cyan,
        control,
        border
    } = paletteColors(scheme, palette)
    const signature = [bg, text, muted, cyan, control, border].join()
    if (lastDefinition.get(api) === signature) return customName

    const dark = ink(bg) === '#ffffff'
    const syntax = dark ? monacoTheme : monacoLightTheme
    const foreground = readable(text, bg)
    const accent = readable(cyan, bg)
    const menuText = readable(text, control)
    const ui: Record<string, string> = {
        ...syntax.colors,
        'editor.background': bg,
        'editorGutter.background': bg,
        'minimap.background': bg,
        'editor.foreground': foreground,
        'editor.lineHighlightBackground': `${foreground}0d`,
        'editor.selectionBackground': `${accent}40`,
        'editorCursor.foreground': accent,
        'editorLineNumber.foreground': readable(muted, bg),
        'editorLineNumber.activeForeground': accent,
        'editorWhitespace.foreground': border,
        'editorSuggestWidget.selectedBackground': `${menuText}15`,
        'editorSuggestWidget.highlightForeground': readable(cyan, control),
        'menu.selectionBackground': `${cyan}29`,
        'menu.selectionForeground': menuText,
        'menu.separatorBackground': border
    }
    for (const prefix of ['editorWidget', 'editorHoverWidget', 'editorSuggestWidget', 'menu']) {
        ui[`${prefix}.background`] = control
        ui[`${prefix}.foreground`] = menuText
        ui[`${prefix}.border`] = border
    }
    api.defineTheme(customName, {
        base: dark ? 'vs-dark' : 'vs',
        inherit: true,
        // The original dark theme has a default token background that overrides editor.background.
        rules: syntax.rules.filter((rule) => rule.token !== ''),
        colors: ui
    })
    lastDefinition.set(api, signature)
    return customName
}
