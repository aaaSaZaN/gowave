import { z } from 'zod'

export type Scheme = 'dark' | 'light'
export const presets = ['gowave', 'graphite', 'midnight', 'nord', 'amoled', 'sakura'] as const
export type Preset = (typeof presets)[number]

// These are the editable base shades. The untouched palette keeps the original CSS,
// including its exact hover, gradient and translucent surface colors.
export const tones = {
    cyan: '#15aabf',
    blue: '#228be6',
    violet: '#7950f2',
    green: '#40c057',
    orange: '#fd7e14',
    red: '#fa5252',
    pink: '#e64980',
    teal: '#12b886',
    yellow: '#fab005',
    indigo: '#4c6ef5',
    grape: '#be4bdb',
    lime: '#82c91e',
    gray: '#868e96'
}

export const accents = ['cyan', 'blue', 'violet', 'green', 'orange', 'red', 'pink'] as const
export const groups = {
    surfaces: [
        'background',
        'header',
        'card',
        'editorBackground',
        'dialog',
        'control',
        'input',
        'hover',
        'border',
        'tooltip'
    ],
    typography: ['text', 'heading', 'muted', 'placeholder', 'link', 'tooltipText'],
    actions: ['primary', 'primaryText', 'teal', 'red', 'yellow', 'blue', 'orange'],
    other: ['green', 'violet', 'indigo', 'grape', 'pink', 'lime', 'gray', 'snowfall'],
    json: [
        'jsonBackground',
        'jsonText',
        'jsonKey',
        'jsonCount',
        'jsonString',
        'jsonNumber',
        'jsonBoolean',
        'jsonBracket',
        'jsonNull'
    ]
} as const
export type ColorKey = 'cyan' | (typeof groups)[keyof typeof groups][number]
type Colors = Record<ColorKey, string>
type Base = Pick<
    Colors,
    | 'cyan'
    | 'background'
    | 'card'
    | 'control'
    | 'hover'
    | 'border'
    | 'text'
    | 'heading'
    | 'muted'
    | 'placeholder'
>

const jsonColors = {
    dark: {
        jsonBackground: '#0d1117',
        jsonText: '#ffffff',
        jsonKey: '#e6edf3',
        jsonCount: '#8b949e',
        jsonString: '#a5d6ff',
        jsonNumber: '#d2a8ff',
        jsonBoolean: '#ff7b72',
        jsonBracket: '#56d364',
        jsonNull: '#008000'
    },
    light: {
        jsonBackground: '#ffffff',
        jsonText: '#1f2328',
        jsonKey: '#1f2328',
        jsonCount: '#59636e',
        jsonString: '#0a3069',
        jsonNumber: '#8250df',
        jsonBoolean: '#cf222e',
        jsonBracket: '#1a7f37',
        jsonNull: '#cf222e'
    }
}

const themes: Record<Scheme, Record<Preset, Base>> = {
    dark: {
        gowave: {
            cyan: tones.cyan,
            background: '#161b22',
            card: '#1b1f26',
            control: '#21262d',
            hover: '#30363d',
            border: '#484f58',
            text: '#c9d1d9',
            heading: '#ffffff',
            muted: '#8b949e',
            placeholder: '#6e7681'
        },
        graphite: {
            cyan: '#a78bfa',
            background: '#171719',
            card: '#202023',
            control: '#29292d',
            hover: '#343439',
            border: '#48484f',
            text: '#dedee3',
            heading: '#fafafa',
            muted: '#aaaab4',
            placeholder: '#9696a0'
        },
        midnight: {
            cyan: '#60a5fa',
            background: '#0a1121',
            card: '#101d34',
            control: '#192a47',
            hover: '#21365a',
            border: '#324b70',
            text: '#d3e2f9',
            heading: '#f2f7ff',
            muted: '#99b1d5',
            placeholder: '#8299bd'
        },
        nord: {
            cyan: '#88c0d0',
            background: '#2e3440',
            card: '#373e4c',
            control: '#3b4252',
            hover: '#434c5e',
            border: '#586680',
            text: '#e5e9f0',
            heading: '#eceff4',
            muted: '#b8c5d9',
            placeholder: '#a5b3ca'
        },
        amoled: {
            cyan: '#34d399',
            background: '#000000',
            card: '#0c0c0c',
            control: '#171717',
            hover: '#242424',
            border: '#383838',
            text: '#eeeeee',
            heading: '#ffffff',
            muted: '#a3a3a3',
            placeholder: '#858585'
        },
        sakura: {
            cyan: '#f18fb8',
            background: '#221820',
            card: '#2e202a',
            control: '#392935',
            hover: '#493544',
            border: '#65495c',
            text: '#eedce7',
            heading: '#fff5fa',
            muted: '#c4a4b8',
            placeholder: '#af8ea3'
        }
    },
    light: {
        gowave: {
            cyan: tones.cyan,
            background: '#f6f8fa',
            card: '#ffffff',
            control: '#ffffff',
            hover: '#f8f9fa',
            border: '#ced4da',
            text: '#24292f',
            heading: '#24292f',
            muted: '#868e96',
            placeholder: '#adb5bd'
        },
        graphite: {
            cyan: '#7351ca',
            background: '#f2f2f5',
            card: '#ffffff',
            control: '#fafafd',
            hover: '#eae9f1',
            border: '#d1d0db',
            text: '#33323e',
            heading: '#1c1b27',
            muted: '#656373',
            placeholder: '#81808e'
        },
        midnight: {
            cyan: '#2667c9',
            background: '#eaf1fc',
            card: '#fcfdff',
            control: '#f5f9ff',
            hover: '#dfebff',
            border: '#bfd1eb',
            text: '#223454',
            heading: '#102444',
            muted: '#516789',
            placeholder: '#6d83a4'
        },
        nord: {
            cyan: '#397185',
            background: '#e5e9f0',
            card: '#f8fafc',
            control: '#eceff4',
            hover: '#dce4ef',
            border: '#becadb',
            text: '#3b4252',
            heading: '#2e3440',
            muted: '#59677d',
            placeholder: '#708097'
        },
        amoled: {
            cyan: '#08795d',
            background: '#ffffff',
            card: '#ffffff',
            control: '#f7faf9',
            hover: '#edf5f2',
            border: '#c8d6d2',
            text: '#243330',
            heading: '#101716',
            muted: '#556e66',
            placeholder: '#6f847e'
        },
        sakura: {
            cyan: '#b93773',
            background: '#fff3f7',
            card: '#fffcfd',
            control: '#fff8fa',
            hover: '#fbe5ee',
            border: '#e6c6d4',
            text: '#4b2e3c',
            heading: '#321624',
            muted: '#80576c',
            placeholder: '#9e7589'
        }
    }
}

export function normalizeHex(value: string): string | undefined {
    const hex = value.trim().replace(/^#/, '').toLowerCase()
    if (/^[\da-f]{6}$/.test(hex)) return `#${hex}`
    if (/^[\da-f]{3}$/.test(hex)) return `#${hex.replace(/./g, '$&$&')}`
    return undefined
}

const colorSchema = z.partialRecord(
    z.enum(['cyan', ...Object.values(groups).flat()]),
    z
        .string()
        .regex(/^#[\da-f]{6}$/i)
        .toLowerCase()
)

const labelSchema = z
    .string()
    .trim()
    .min(1)
    .max(64)
    .regex(/^[^\p{Cc}\u202A-\u202E\u2066-\u2069]+$/u)

// Community files use the same public format as downloads. Never accept arbitrary CSS.
export const themeFileSchema = z.strictObject({
    version: z.literal(1),
    name: labelSchema,
    author: labelSchema,
    scheme: z.enum(['dark', 'light']),
    preset: z.enum(presets),
    colors: colorSchema
})
export type ThemeFile = z.infer<typeof themeFileSchema>

const paletteSchema = z
    .object({
        preset: z.enum(presets).catch('gowave'),
        colors: colorSchema.catch({}),
        selected: z
            .object({ name: labelSchema, community: z.boolean() })
            .optional()
            .catch(undefined)
    })
    .catch({ preset: 'gowave', colors: {} })

export type Palette = z.infer<typeof paletteSchema>
export type Palettes = Record<Scheme, Palette> & { themes: ThemeFile[] }
export const paletteKey = 'gowave-palette'

// Skip damaged entries individually, including duplicate keys in an edited local store.
export function collectThemes(values: unknown[]): ThemeFile[] {
    const themes: ThemeFile[] = []
    const seen = new Set<string>()
    for (const value of values) {
        const result = themeFileSchema.safeParse(value)
        if (!result.success) continue
        const file = result.data
        const key = `${file.scheme}:${file.name}`
        if (seen.has(key)) continue
        seen.add(key)
        themes.push(file)
    }
    return themes
}

export function readPalettes(storage?: Pick<Storage, 'getItem'>): Palettes {
    try {
        const value: unknown = JSON.parse((storage ?? localStorage).getItem(paletteKey) ?? '{}')
        return z
            .object({
                dark: paletteSchema,
                light: paletteSchema,
                themes: z.array(z.unknown()).transform(collectThemes).catch([])
            })
            .parse(value)
    } catch {
        return {
            dark: { preset: 'gowave', colors: {} },
            light: { preset: 'gowave', colors: {} },
            themes: []
        }
    }
}

export function importTheme(text: string, existing: ThemeFile[]): ThemeFile {
    const file = themeFileSchema.parse(JSON.parse(text))
    const names = new Set(
        existing.filter((item) => item.scheme === file.scheme).map((item) => item.name)
    )
    const original = file.name
    for (let i = 2; names.has(file.name); i++) {
        const suffix = ` (${i})`
        file.name = original.slice(0, 64 - suffix.length).trimEnd() + suffix
    }
    return file
}

export function selectTheme(state: Palettes, file: ThemeFile, community = false): Palettes {
    const { name, scheme, preset, colors } = file
    return { ...state, [scheme]: { preset, colors, selected: { name, community } } }
}

export function editPalette(state: Palettes, scheme: Scheme, colors: Palette['colors']): Palettes {
    const { preset, selected } = state[scheme]
    const active =
        !selected?.community &&
        state.themes.find((item) => item.scheme === scheme && item.name === selected?.name)
    return {
        ...state,
        [scheme]: { preset, colors, selected: active ? selected : undefined },
        themes: active
            ? state.themes.map((item) => (item === active ? { ...item, colors } : item))
            : state.themes
    }
}

function rgb(hex: string): number[] {
    return [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16))
}

function luminance(hex: string): number {
    return rgb(hex).reduce((sum, channel, i) => {
        const c = channel / 255
        return (
            sum +
            (i === 0 ? 0.2126 : i === 1 ? 0.7152 : 0.0722) *
                (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4)
        )
    }, 0)
}

export function contrast(a: string, b: string): number {
    const x = luminance(a)
    const y = luminance(b)
    return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05)
}

export function ink(fill: string): string {
    return luminance(fill) > 0.179 ? '#000000' : '#ffffff'
}

function shade(hex: string, amount: number): string {
    const target = amount > 0 ? 255 : 0
    return (
        '#' +
        rgb(hex)
            .map((channel) =>
                Math.round(channel + (target - channel) * Math.abs(amount))
                    .toString(16)
                    .padStart(2, '0')
            )
            .join('')
    )
}

// Keep the chosen fill exact. Only adapt the ink used on unfilled icons and links.
export function readable(hex: string, background: string): string {
    const direction = ink(background) === '#ffffff' ? 1 : -1
    let color = hex
    for (let step = 1; step <= 10 && contrast(color, background) < 4.5; step++) {
        color = shade(hex, (step * direction) / 10)
    }
    return color
}

export function paletteColors(scheme: Scheme, { preset, colors }: Palette): Colors {
    const base = { ...tones, ...jsonColors[scheme], ...themes[scheme][preset], ...colors }
    const original = preset === 'gowave' && !colors.cyan
    const primary = colors.primary ?? (original ? '#0c8599' : base.cyan)
    const tooltip = colors.tooltip ?? (preset === 'gowave' ? '#21262d' : base.control)
    return {
        ...base,
        header: colors.header ?? base.background,
        editorBackground:
            colors.editorBackground ??
            (preset === 'gowave' && scheme === 'light' && !colors.background
                ? '#ffffff'
                : base.background),
        dialog: colors.dialog ?? base.background,
        input: colors.input ?? base.control,
        tooltip,
        tooltipText:
            colors.tooltipText ?? readable(preset === 'gowave' ? '#f0f6fc' : base.text, tooltip),
        snowfall: colors.snowfall ?? (scheme === 'dark' ? '#deefff' : '#417fa6'),
        primary,
        primaryText: colors.primaryText ?? (original && !colors.primary ? '#ffffff' : ink(primary)),
        link: colors.link ?? (original ? '#3bc9db' : readable(base.cyan, base.background))
    }
}

const surfaceProperties = {
    background: ['--mantine-color-body', '--mantine-color-dark-7'],
    header: ['--gw-header-bg'],
    card: ['--gw-card-bg', '--gw-raised-bg', '--gw-card-base'],
    editorBackground: ['--gw-editor-bg'],
    dialog: ['--gw-dialog-bg'],
    control: ['--mantine-color-default', '--mantine-color-dark-6', '--gw-control-bg'],
    input: ['--gw-input-background'],
    hover: ['--mantine-color-default-hover', '--mantine-color-dark-5', '--gw-control-hover'],
    border: [
        '--mantine-color-default-border',
        '--mantine-color-dark-4',
        '--gw-panel-border',
        '--gw-tooltip-border',
        '--gw-divider'
    ],
    text: ['--mantine-color-text', '--mantine-color-dark-0', '--mantine-color-dark-1'],
    heading: ['--mantine-color-bright', '--mantine-color-default-color', '--gw-heading'],
    muted: ['--mantine-color-dimmed', '--mantine-color-dark-2'],
    placeholder: ['--mantine-color-placeholder', '--mantine-color-dark-3'],
    link: ['--mantine-color-anchor', '--gw-link'],
    tooltip: ['--gw-tooltip-bg'],
    tooltipText: ['--gw-tooltip-text'],
    snowfall: ['--gw-snowfall'],
    jsonBackground: ['--gw-json-bg'],
    jsonText: ['--gw-json-fg'],
    jsonKey: ['--gw-json-property'],
    jsonCount: ['--gw-json-count'],
    jsonString: ['--gw-json-string'],
    jsonNumber: ['--gw-json-purple'],
    jsonBoolean: ['--gw-json-boolean'],
    jsonBracket: ['--gw-json-bracket'],
    jsonNull: ['--gw-json-null']
}

const ramp = [0.92, 0.78, 0.58, 0.4, 0.24, 0.12, 0, -0.12, -0.24, -0.36]

export function paletteProperties(scheme: Scheme, palette: Palette): Record<string, string> {
    const vars: Record<string, string> = {}
    const colors = paletteColors(scheme, palette)
    const custom = palette.preset !== 'gowave'
    for (const [key, names] of Object.entries(surfaceProperties)) {
        const role = key as keyof typeof surfaceProperties
        if (!palette.colors[role] && (!custom || role in jsonColors[scheme])) continue
        for (const name of names) vars[name] = colors[role]
    }
    if (custom || palette.colors.background) {
        const channels = rgb(colors.background).join(', ')
        vars['--gw-surface-rgb'] = channels
        vars['--gw-scrollbar-track'] = `rgba(${channels}, 0.6)`
    }
    if (custom || palette.colors.text) vars['--gw-fg-rgb'] = rgb(colors.text).join(', ')
    if (palette.colors.tooltip) vars['--gw-tooltip-text'] = colors.tooltipText
    // Keep the palette reachable from the header and the mobile menu after a bad edit.
    if (custom || palette.colors.control || palette.colors.text) {
        vars['--gw-menu-ink'] = readable(colors.text, colors.control)
    }
    if (custom || palette.colors.header || palette.colors.background || palette.colors.gray) {
        vars['--gw-header-ink'] = readable(colors.heading, colors.header)
    }
    if (palette.colors.jsonNull)
        vars['--gw-json-null-bg'] = `rgba(${rgb(colors.jsonNull).join(', ')}, 0.14)`
    for (const key of Object.keys(tones) as (keyof typeof tones)[]) {
        const tinted = palette.colors[key] || (key === 'cyan' && custom)
        if (!tinted && !palette.colors.card && !(custom && scheme === 'light')) continue
        const base = colors[key]
        const prefix = `--mantine-color-${key}`
        const foreground = readable(base, colors.card)
        // Status badges and table text use dark-mode shades even on light surfaces.
        // Adjust their ink without replacing the original semantic fills.
        vars[`${prefix}-4`] = foreground
        vars[`${prefix}-5`] = foreground
        if (!tinted) continue
        const channels = rgb(base).join(', ')
        vars[`--gw-${key}-rgb`] = channels
        ramp.forEach((amount, index) => {
            vars[`${prefix}-${index}`] ??= shade(base, amount)
        })
        if (scheme === 'light') vars[`${prefix}-7`] = foreground
        vars[`${prefix}-text`] = foreground
        vars[`${prefix}-light-color`] = foreground
        vars[`${prefix}-outline`] = foreground
        vars[`${prefix}-light`] = `rgba(${channels}, ${scheme === 'dark' ? 0.15 : 0.1})`
        vars[`${prefix}-light-hover`] = `rgba(${channels}, ${scheme === 'dark' ? 0.2 : 0.15})`
        vars[`${prefix}-outline-hover`] = `rgba(${channels}, 0.05)`
        if (key === 'red') vars['--mantine-color-error'] = foreground
        if (key === 'teal') vars['--mantine-color-success'] = foreground
        if (key === 'cyan') {
            vars['--gw-accent'] = foreground
            vars['--gw-scrollbar'] = readable(base, colors.background)
            vars['--gw-scrollbar-end'] = base
            vars['--gw-accent-hover'] = shade(base, 0.2)
            vars['--mantine-color-anchor'] = colors.link
            vars['--gw-link'] = colors.link
        } else {
            if (key === 'gray') {
                for (const shade of [4, 6, 7]) {
                    vars[`--mantine-color-shaded-gray-${shade}`] =
                        vars[`${prefix}-${shade}`] ?? base
                }
            }
            setFill(vars, prefix, base)
        }
    }
    if (custom || palette.colors.cyan || palette.colors.primary) {
        setFill(vars, '--mantine-color-cyan', colors.primary)
        vars['--mantine-primary-color-contrast'] = ink(colors.primary)
    }
    if (palette.colors.primaryText) vars['--mantine-color-cyan-contrast'] = colors.primaryText
    return vars
}

function setFill(vars: Record<string, string>, prefix: string, fill: string): void {
    vars[`${prefix}-filled`] = fill
    vars[`${prefix}-contrast`] = ink(fill)
    vars[`${prefix}-filled-hover`] = shade(fill, ink(fill) === '#ffffff' ? -0.12 : 0.12)
}
