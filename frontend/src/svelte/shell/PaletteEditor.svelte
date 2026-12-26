<script lang="ts">
    import { onDestroy } from 'svelte'
    import { locale } from '../i18n.svelte'
    import {
        accents,
        type ColorKey,
        contrast,
        editPalette,
        groups,
        ink,
        normalizeHex,
        type Palette,
        type Preset,
        paletteColors,
        presets,
        readable,
        type Scheme,
        tones
    } from '../palette'
    import { theme } from '../theme.svelte'
    import Accordion from '../ui/Accordion.svelte'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import { dismissContainingDialog } from '../ui/dialog-motion'
    import Icon from '../ui/Icon.svelte'
    import JsonTree from '../ui/JsonTree.svelte'
    import { notifications } from '../ui/notification-state.svelte'
    import Overlay from '../ui/Overlay.svelte'
    import ThemeLibrary from './ThemeLibrary.svelte'

    let { close }: { close: () => void } = $props()

    const sections = Object.keys(groups) as (keyof typeof groups)[]
    const modes = ['dark', 'light'] as const
    const id = $props.id()
    const t = $derived(locale.t)
    const scheme = $derived(theme.scheme)
    const palette = $derived(theme.palettes[scheme])
    const colors = $derived(paletteColors(scheme, palette))
    let inputs = $state<Partial<Record<ColorKey, string>>>({})
    let editing = $state(false)
    const invalid = $derived(Object.values(inputs).some((value) => !normalizeHex(value)))
    const lowContrast = $derived(
        [colors.background, colors.dialog, colors.card, colors.input].some(
            (bg) => contrast(colors.text, bg) < 3
        ) ||
            [colors.header, colors.dialog, colors.control].some(
                (bg) => contrast(colors.heading, bg) < 3
            ) ||
            contrast(colors.primary, colors.primaryText) < 3
    )

    onDestroy(theme.discardPreview)

    function setMode(mode: Scheme): void {
        inputs = {}
        editing = false
        theme.preview(mode, theme.palettes)
    }

    function update(value: Palette): void {
        theme.preview(scheme, { ...theme.palettes, [scheme]: value })
    }

    function selectPreset(preset: Preset): void {
        inputs = {}
        editing = false
        update({ preset, colors: {} })
    }

    function setColor(key: ColorKey, value?: string): void {
        delete inputs[key]
        const overrides = { ...palette.colors }
        if (value) overrides[key] = value
        else delete overrides[key]
        theme.preview(scheme, editPalette(theme.palettes, scheme, overrides))
    }

    function edit(key: ColorKey, value: string): void {
        const hex = normalizeHex(value)
        if (hex) setColor(key, hex)
        inputs[key] = value
    }

    function save(event: MouseEvent): void {
        if (invalid || editing) return
        if (!theme.savePreview()) {
            notifications.show({
                title: t('palette.title'),
                message: t('palette.storage'),
                color: 'red'
            })
        }
        dismissContainingDialog(event)
    }
</script>

{#snippet field(key: ColorKey)}
    {const label = $derived(t(`palette.${key}`))}
    {const raw = $derived(inputs[key])}
    {const error = $derived(raw !== undefined && !normalizeHex(raw))}
    <div class="color-row">
        <label for={`${id}-${key}`}>{label}</label>
        <ActionIcon
            label={t('palette.restore', { label })}
            icon="TbArrowBackUp"
            size={32}
            iconSize={17}
            subtle
            disabled={!error && !palette.colors[key]}
            onclick={() => setColor(key)}
        />
        <div class={['hex', { error }]} dir="ltr">
            <input
                type="color"
                value={colors[key]}
                aria-label={t('palette.pick', { label })}
                title={t('palette.pick', { label })}
                oninput={(event) => setColor(key, event.currentTarget.value)}
            >
            <input
                type="text"
                id={`${id}-${key}`}
                name={`palette-${key}`}
                spellcheck={false}
                autocomplete="off"
                autocapitalize="off"
                aria-invalid={error}
                aria-describedby={error ? `${id}-error` : undefined}
                value={raw ?? colors[key].toUpperCase()}
                oninput={(event) => edit(key, event.currentTarget.value)}
                onblur={() => {
                    if (!error) delete inputs[key]
                }}
            >
        </div>
    </div>
{/snippet}

<Overlay
    drawer
    class={lowContrast ? 'palette-editor low-contrast' : 'palette-editor'}
    title={t('palette.title')}
    icon="TbPalette"
    width={440}
    {close}
>
    <div
        class="palette"
        style:--selection={readable(
            colors.cyan,
            lowContrast ? (scheme === 'dark' ? '#161b22' : '#f6f8fa') : colors.dialog
        )}
    >
        <fieldset class="modes" aria-label={t('header-controls.theme')}>
            {#each modes as mode (mode)}
                <button type="button" aria-pressed={scheme === mode} onclick={() => setMode(mode)}>
                    <Icon name={mode === 'dark' ? 'PiMoon' : 'PiSun'} size={18} />
                    {t(`palette.${mode}`)}
                </button>
            {/each}
        </fieldset>

        <section>
            <h3>{t('palette.presets')}</h3>
            <div class="presets">
                {#each presets as preset (preset)}
                    {const active = $derived(!palette.selected && preset === palette.preset)}
                    {const sample = $derived(
                        active ? colors : paletteColors(scheme, { preset, colors: {} })
                    )}
                    <button
                        type="button"
                        aria-pressed={active}
                        onclick={() => selectPreset(preset)}
                    >
                        <span
                            class="mini"
                            aria-hidden="true"
                            style:background={sample.background}
                            style:--mini-accent={sample.cyan}
                            style:--mini-card={sample.card}
                            style:--mini-text={sample.text}
                            style:--mini-muted={sample.muted}
                        >
                            <span class="mini-nav" style:background={sample.header}></span>
                            <span class="mini-card"></span><span class="mini-card"></span>
                        </span>
                        <span class="preset-name">
                            {t(
                                `palette.${preset === 'amoled' && scheme === 'light' ? 'snow' : preset}`
                            )}
                            {#if active}
                                <Icon name="TbCheck" size={16} />
                            {/if}
                        </span>
                    </button>
                {/each}
            </div>
        </section>

        <ThemeLibrary {invalid} bind:editing clearInputs={() => (inputs = {})} />

        <section class="accent">
            {@render field('cyan')}
            <div class="swatches">
                {#each accents as tone (tone)}
                    {const color = $derived(tones[tone])}
                    <button
                        type="button"
                        aria-label={`${t('palette.cyan')} ${color.toUpperCase()}`}
                        title={color.toUpperCase()}
                        aria-pressed={color === colors.cyan}
                        style:--swatch={color}
                        style:color={ink(color)}
                        onclick={() =>
                            setColor(
                                'cyan',
                                tone === 'cyan' && palette.preset === 'gowave' ? undefined : color
                            )}
                    >
                        {#if color === colors.cyan}
                            <Icon name="TbCheck" size={18} />
                        {/if}
                    </button>
                {/each}
            </div>
        </section>

        <section class="details">
            {#each sections as section (section)}
                <Accordion>
                    {#snippet heading()}
                        <span class="section-label">
                            {t(`palette.${section}`)}
                            <span class="chips" aria-hidden="true">
                                {#each groups[section].slice(0, 4) as key (key)}
                                    <span style:background={colors[key]}></span>
                                {/each}
                            </span>
                        </span>
                    {/snippet}
                    <div class="fields">
                        {#if section === 'json'}
                            <JsonTree
                                value={{ panel: 'Gowave', users: 42, online: true, tag: null }}
                            />
                        {/if}
                        {#each groups[section] as key (key)}
                            {@render field(key)}
                        {/each}
                    </div>
                </Accordion>
            {/each}
        </section>
        <p class="hint">{t('palette.local')}</p>
    </div>

    <footer>
        {#if invalid}
            <p role="alert" id={`${id}-error`}>{t('palette.invalid')}</p>
        {:else if lowContrast}
            <p role="status">{t('palette.contrast')}</p>
        {/if}
        <div class="actions">
            <Button
                icon="TbRestore"
                variant="subtle"
                color="gray"
                onclick={() => selectPreset('gowave')}
            >
                {t('common.action.reset')}
            </Button>
            <Button onclick={dismissContainingDialog}>{t('common.action.cancel')}</Button>
            <Button variant="filled" disabled={invalid || editing} onclick={save}
                >{t('common.action.save')}</Button
            >
        </div>
    </footer>
</Overlay>

<style>
    :global(dialog.palette-editor) {
        scroll-padding-block: 72px 100px;
    }

    :global(dialog.panel-overlay.palette-editor::backdrop) {
        background: rgb(0 0 0 / 6%);
    }

    :global(dialog.palette-editor .overlay-header) {
        background: var(--gw-dialog-bg, var(--mantine-color-body));
    }

    :global(dialog.palette-editor .drawer-content) {
        display: flex;
        flex-direction: column;
        min-height: 100%;
    }

    :global(dialog.panel-overlay.palette-editor.mobile-fullscreen .drawer-body) {
        display: flex;
        flex: 1;
        flex-direction: column;
        padding: 0;
    }

    /* A bad text/background combination must never hide the way back. */
    :global(dialog.palette-editor.low-contrast) {
        --mantine-color-body: light-dark(#f6f8fa, #161b22);
        --gw-dialog-bg: var(--mantine-color-body);
        --mantine-color-bright: light-dark(#24292f, #ffffff);
        --gw-heading: var(--mantine-color-bright);
        --mantine-color-text: light-dark(#24292f, #c9d1d9);
        --mantine-color-dimmed: light-dark(#59636e, #a4afbb);
        --mantine-color-default: light-dark(#ffffff, #21262d);
        --gw-input-background: var(--mantine-color-default);
        --mantine-color-default-color: var(--mantine-color-text);
        --mantine-color-cyan-contrast: var(--mantine-primary-color-contrast);
        --mantine-color-gray-light-color: var(--mantine-color-text);
        --gw-raised-bg: light-dark(#ffffff, #1b1f26);
    }

    .palette {
        display: grid;
        gap: 20px;
        padding: 16px 20px;
        font-size: var(--mantine-font-size-sm);
    }

    .palette button {
        border: 0;
        padding: 0;
        color: inherit;
        background: transparent;
        font-weight: 500;
    }

    .modes {
        display: flex;
        margin: 0;
        border: 0;
        padding: 4px;
        border-radius: var(--mantine-radius-md);
        background: color-mix(in srgb, var(--mantine-color-text) 7%, transparent);
    }

    .modes button {
        display: flex;
        flex: 1;
        align-items: center;
        justify-content: center;
        gap: 8px;
        min-height: 36px;
        border-radius: var(--mantine-radius-sm);
    }

    .modes [aria-pressed="true"] {
        background: var(--mantine-color-default);
        box-shadow:
            inset 0 0 0 1px var(--mantine-color-default-border),
            var(--mantine-shadow-xs);
        color: var(--mantine-color-default-color);
        font-weight: 600;
    }

    h3,
    .accent :global(label) {
        margin: 0;
        font-size: var(--mantine-font-size-sm);
        font-weight: 600;
    }

    .presets {
        display: grid;
        grid-template-columns: repeat(3, minmax(0, 1fr));
        gap: 10px;
        margin-block-start: 10px;
    }

    .presets button {
        display: grid;
        overflow: hidden;
        border: 1px solid var(--mantine-color-default-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
    }

    .mini {
        display: grid;
        grid-template-columns: 1fr 1fr;
        grid-template-rows: 18px 26px;
        gap: 5px;
        padding: 0 7px 7px;
    }

    .mini-nav {
        display: flex;
        grid-column: 1 / -1;
        align-items: center;
        gap: 5px;
        margin-inline: -7px;
        padding-inline: 8px;
        border-block-end: 1px solid color-mix(in srgb, var(--mini-text) 15%, transparent);
    }

    .mini-nav::before,
    .mini-nav::after,
    .mini-card::before,
    .mini-card::after {
        content: "";
        border-radius: 2px;
    }

    .mini-nav::before {
        width: 22%;
        height: 3px;
        background: var(--mini-text);
    }

    .mini-nav::after {
        margin-inline-start: auto;
        width: 18%;
        height: 7px;
        background: var(--mini-accent);
    }

    .mini-card {
        display: grid;
        gap: 4px;
        align-content: center;
        padding: 6px;
        border-radius: 4px;
        background: var(--mini-card);
        box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--mini-text) 10%, transparent);
    }

    .mini-card::before {
        width: 45%;
        height: 4px;
        background: var(--mini-accent);
    }

    .mini-card::after {
        width: 75%;
        height: 3px;
        background: var(--mini-muted);
    }

    .mini-card:last-child::before {
        width: 65%;
        background: var(--mini-text);
    }

    .preset-name {
        display: flex;
        justify-content: center;
        align-items: center;
        gap: 4px;
        min-height: 30px;
        font-size: var(--mantine-font-size-xs);
    }

    .presets [aria-pressed="true"] {
        border-color: var(--selection);
        box-shadow: 0 0 0 1px var(--selection);
        color: var(--selection);
        font-weight: 600;
    }

    @media (hover: hover) and (pointer: fine) {
        .presets button:hover {
            border-color: var(--selection);
        }

        .modes button:hover {
            background: var(--mantine-color-default-hover);
        }

        .swatches button:hover::before {
            box-shadow: 0 0 0 2px var(--mantine-color-default-border);
        }
    }

    .swatches {
        display: grid;
        grid-template-columns: repeat(7, minmax(0, 1fr));
        justify-items: center;
        margin-top: 6px;
    }

    .swatches button {
        display: grid;
        place-items: center;
        position: relative;
        width: min(100%, 44px);
        height: 44px;
        border-radius: 50%;
    }

    .swatches button::before {
        position: absolute;
        width: min(80%, 32px);
        aspect-ratio: 1;
        content: "";
        border-radius: 50%;
        background: var(--swatch);
    }

    .swatches [aria-pressed="true"]::before {
        outline: 2px solid var(--swatch);
        outline-offset: 2px;
    }

    .swatches :global(svg) {
        position: relative;
    }

    .palette button:focus-visible {
        outline-color: var(--selection);
    }

    @media (prefers-reduced-motion: no-preference) {
        .palette :where(button) {
            transition: transform 120ms ease-out;
        }

        .palette button:active {
            transform: scale(0.97);
        }
    }

    .details,
    .fields {
        display: grid;
        gap: 8px;
    }

    .details > :global(details > summary > span:first-child) {
        flex: 1;
    }

    .fields :global(.json-report) {
        font-size: var(--mantine-font-size-xs);
    }

    .section-label {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 6px;
    }

    .chips {
        display: flex;
        padding-inline-start: 5px;
    }

    .chips span {
        width: 18px;
        height: 18px;
        margin-inline-start: -5px;
        border: 1px solid var(--mantine-color-body);
        border-radius: 50%;
        box-shadow: inset 0 0 0 1px rgba(var(--gw-fg-rgb), 0.12);
    }

    .color-row {
        display: flex;
        align-items: center;
        gap: 6px;
        min-height: 40px;
    }

    .color-row label {
        flex: 1;
        min-width: 0;
        overflow-wrap: anywhere;
    }

    .color-row :global(button:disabled) {
        visibility: hidden;
    }

    .hex {
        display: flex;
        flex: none;
        align-items: center;
        padding-inline: 3px 6px;
        border: 1px solid var(--mantine-color-default-border);
        border-radius: var(--mantine-radius-md);
        background: var(--mantine-color-default);
    }

    .hex:focus-within {
        border-color: var(--selection);
    }

    .hex.error {
        border-color: var(--mantine-color-error);
    }

    input {
        padding: 0;
        border: 0;
        margin: 0;
        background: transparent;
        color: var(--mantine-color-default-color);
    }

    input[type="text"] {
        width: 8ch;
        margin-inline-start: 4px;
        font: 14px var(--mantine-font-family-monospace);
        outline: none;
    }

    input[type="text"]:focus-visible {
        text-decoration: underline;
        text-underline-offset: 3px;
        text-decoration-color: var(--selection);
    }

    input[type="color"] {
        width: 34px;
        height: 34px;
        padding: 4px;
        cursor: pointer;
    }

    input[type="color"]::-webkit-color-swatch-wrapper {
        padding: 0;
    }

    input[type="color"]::-webkit-color-swatch {
        border: 1px solid rgba(var(--gw-fg-rgb), 0.16);
        border-radius: 6px;
    }

    input[type="color"]::-moz-color-swatch {
        border: 1px solid rgba(var(--gw-fg-rgb), 0.16);
        border-radius: 6px;
    }

    p {
        margin: 0;
        font-size: var(--mantine-font-size-xs);
    }

    .hint {
        color: var(--mantine-color-dimmed);
        text-align: center;
    }

    footer {
        position: sticky;
        bottom: 0;
        margin-block-start: auto;
        padding: 14px 20px max(14px, env(safe-area-inset-bottom, 0px));
        border-block-start: 1px solid rgba(var(--gw-fg-rgb), 0.1);
        background: var(--gw-dialog-bg, var(--mantine-color-body));
    }

    footer p {
        margin-block-end: 10px;
    }

    .actions {
        display: flex;
        align-items: center;
        gap: 8px;
    }

    .actions :global(button:first-child) {
        margin-inline-end: auto;
        padding-inline: 4px;
    }

    @media (max-width: 27rem) {
        .palette {
            gap: 14px;
        }

        .details > :global(details > summary) {
            padding-block: 10px;
        }

        .palette,
        footer {
            padding-inline: 12px;
        }

        .presets {
            gap: 8px;
        }

        .actions {
            gap: 5px;
        }

        .actions :global(.mantine-Button-section) {
            display: none;
        }

        input[type="text"] {
            font-size: 16px;
        }
    }
</style>
