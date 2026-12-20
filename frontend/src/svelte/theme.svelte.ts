import { MediaQuery } from 'svelte/reactivity'
import { type Palettes, paletteKey, readPalettes, type Scheme } from './palette'

// Preserve the theme selected by an existing React dashboard.
const COLOR_SCHEME_KEY = 'mantine-color-scheme-value'
type ColorScheme = 'auto' | Scheme
const systemDark = new MediaQuery('(prefers-color-scheme: dark)')

function restoreTheme(): ColorScheme {
    try {
        const value = localStorage.getItem(COLOR_SCHEME_KEY)
        if (value === 'light' || value === 'auto') return value
    } catch {
        // The dashboard still works when browser storage is disabled.
    }
    return 'dark'
}

let preference = $state(restoreTheme())
let saved = $state.raw(readPalettes())
let preview = $state.raw<{ scheme: Scheme; palettes: Palettes }>()
const scheme = $derived(
    preference === 'auto' ? (systemDark.current ? 'dark' : 'light') : preference
)

function setScheme(value: Scheme): boolean {
    preference = value
    try {
        localStorage.setItem(COLOR_SCHEME_KEY, preference)
        return true
    } catch {
        return false
    }
}

export const theme = {
    get scheme() {
        return preview?.scheme ?? scheme
    },
    get palettes() {
        return preview?.palettes ?? saved
    },
    toggle() {
        setScheme(scheme === 'dark' ? 'light' : 'dark')
    },
    preview(scheme: Scheme, palettes: Palettes) {
        preview = { scheme, palettes }
    },
    discardPreview() {
        preview = undefined
    },
    savePreview(): boolean {
        if (!preview) return true
        const schemeStored = scheme === preview.scheme || setScheme(preview.scheme)
        saved = preview.palettes
        preview = undefined
        try {
            localStorage.setItem(paletteKey, JSON.stringify(saved))
            return schemeStored
        } catch {
            return false
        }
    }
}
