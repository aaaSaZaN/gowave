<script module lang="ts">
    import { collectThemes, themeFileSchema } from '../palette'

    const bundled = collectThemes(
        Object.values(
            import.meta.glob<unknown>('../themes/*.json', {
                eager: true,
                import: 'default'
            })
        )
    )
</script>

<script lang="ts">
    import { tick } from 'svelte'
    import { downloadJson } from '../download-json'
    import { locale } from '../i18n.svelte'
    import { importTheme, paletteColors, selectTheme, type ThemeFile } from '../palette'
    import { theme } from '../theme.svelte'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import Icon from '../ui/Icon.svelte'
    import TextInput from '../ui/TextInput.svelte'

    let {
        invalid,
        editing = $bindable(false),
        clearInputs
    }: {
        invalid: boolean
        editing: boolean
        clearInputs: () => void
    } = $props()

    const t = $derived(locale.t)
    const scheme = $derived(theme.scheme)
    const palettes = $derived(theme.palettes)
    const current = $derived(palettes[scheme])
    const local = $derived(palettes.themes.filter((file) => file.scheme === scheme))
    const community = $derived(bundled.filter((file) => file.scheme === scheme))
    const active = $derived(
        (current.selected?.community ? community : local).find(
            (file) => file.name === current.selected?.name
        )
    )
    const id = $props.id()
    let picker: HTMLInputElement
    let action = $state<'create' | 'edit' | 'export'>('create')
    let name = $state('')
    let author = $state('')
    let error = $state('')
    let reading = $state(false)

    function choose(file: ThemeFile, published = false, themes = palettes.themes) {
        error = ''
        editing = false
        clearInputs()
        theme.preview(file.scheme, selectTheme({ ...palettes, themes }, file, published))
    }

    async function upload() {
        const file = picker.files?.[0]
        if (!file || reading) return
        picker.value = ''
        reading = true
        error = ''
        try {
            if (file.size > 16384) throw new Error('Theme too large')
            const text = await file.text()
            if (!picker?.isConnected) return
            const entry = importTheme(text, palettes.themes)
            choose(entry, false, [entry, ...palettes.themes])
        } catch {
            error = t('palette.badFile')
        } finally {
            reading = false
        }
    }

    async function start(kind: typeof action) {
        error = ''
        action = kind
        name =
            kind === 'create'
                ? ''
                : (active?.name ??
                  t(
                      `palette.${current.preset === 'amoled' && scheme === 'light' ? 'snow' : current.preset}`
                  ))
        author = kind === 'create' ? '' : (active?.author ?? '')
        editing = true
        await tick()
        document.getElementById(id)?.focus()
    }

    function submit(event: SubmitEvent) {
        event.preventDefault()
        if (invalid) return
        const result = themeFileSchema.safeParse({
            version: 1,
            name,
            author: author.trim() || 'XXX',
            scheme,
            preset: current.preset,
            colors: current.colors
        })
        if (!result.success) {
            error = t('palette.badName')
            return
        }
        const file = result.data
        if (action === 'export') {
            const slug = file.name.replace(/[^\p{L}\p{N}_-]+/gu, '-')
            downloadJson(`gowave-${slug}-${scheme}`, JSON.stringify(file, null, 2))
            editing = false
            error = ''
            return
        }
        const previous = action === 'edit' ? active : undefined
        if (local.some((item) => item !== previous && item.name === file.name)) {
            error = t('palette.duplicate')
            return
        }
        choose(file, false, [file, ...palettes.themes.filter((item) => item !== previous)])
    }

    function remove(file: ThemeFile) {
        const themes = palettes.themes.filter((item) => item !== file)
        const palette = file === active ? { preset: current.preset, colors: {} } : current
        if (file === active) clearInputs()
        theme.preview(scheme, { ...palettes, themes, [scheme]: palette })
        error = ''
    }
</script>

<section class="library" aria-label={t('palette.library')}>
    <input bind:this={picker} type="file" accept=".json,application/json" hidden onchange={upload}>
    {#if editing}
        <form onsubmit={submit}>
            <div class="row">
                <strong
                    >{action === 'create'
                        ? t('palette.newTheme')
                        : action === 'edit'
                          ? t('common.action.edit')
                          : t('palette.export')}</strong
                >
                <ActionIcon
                    icon="TbX"
                    size={30}
                    iconSize={17}
                    subtle
                    label={t('common.action.close')}
                    onclick={() => {
                        editing = false
                        error = ''
                    }}
                />
            </div>
            <div class="metadata">
                <TextInput
                    {id}
                    label={t('palette.name')}
                    required
                    maxlength={64}
                    bind:value={name}
                />
                <TextInput
                    label={t('palette.author')}
                    placeholder="XXX"
                    maxlength={64}
                    bind:value={author}
                />
            </div>
            {#if action === 'create'}
                <p>{t('palette.fromCurrent')}</p>
            {/if}
            <Button
                type="submit"
                variant="filled"
                disabled={invalid || !name.trim()}
                icon={action === 'export' ? 'TbDownload' : 'TbCheck'}
            >
                {action === 'export'
                    ? t('common.action.download')
                    : action === 'create'
                      ? t('common.action.add')
                      : t('common.action.update')}
            </Button>
        </form>
    {:else}
        <div class="toolbar">
            <Button
                size="xs"
                icon="TbPlus"
                disabled={invalid || reading}
                onclick={() => start('create')}
                >{t('palette.newTheme')}</Button
            >
            <Button size="xs" icon="TbUpload" pending={reading} onclick={() => picker.click()}
                >{t('palette.import')}</Button
            >
            <Button
                size="xs"
                icon="TbDownload"
                disabled={invalid || reading}
                onclick={() => start('export')}
                >{t('palette.export')}</Button
            >
        </div>
    {/if}
    {#if error}
        <p role="alert">{error}</p>
    {/if}
    {#if !editing}
        {#each [local, community] as files, index}
            {#if files.length}
                <strong>{index === 0 ? t('palette.library') : t('palette.community')}</strong>
                <div class="list">
                    {#each files as file (file.name)}
                        {const sample = $derived(paletteColors(scheme, file))}
                        <div class={['row entry', { active: active === file }]}>
                            <button
                                type="button"
                                class="pick"
                                aria-pressed={active === file}
                                onclick={() => choose(file, index === 1)}
                            >
                                <span
                                    class="swatch"
                                    style:background={sample.background}
                                    style:color={sample.cyan}
                                >
                                    {#if active === file}
                                        <Icon name="TbCheck" size={17} />
                                    {/if}
                                </span>
                                <span class="credit">
                                    <bdi>{file.name}</bdi>
                                    <small>{t('palette.author')} · <bdi>{file.author}</bdi></small>
                                </span>
                            </button>
                            {#if index === 0}
                                {#if file === active}
                                    <ActionIcon
                                        icon="TbEdit"
                                        size={32}
                                        iconSize={17}
                                        subtle
                                        label={t('common.action.edit')}
                                        onclick={() => start('edit')}
                                    />
                                {/if}
                                <ActionIcon
                                    icon="TbTrash"
                                    size={32}
                                    iconSize={17}
                                    subtle
                                    label={t('palette.remove', { name: file.name })}
                                    onclick={() => remove(file)}
                                />
                            {/if}
                        </div>
                    {/each}
                </div>
            {/if}
        {/each}
        {#if active && !current.selected?.community}
            <p>{t('palette.editHint')}</p>
        {/if}
    {/if}
</section>

<style>
    .library,
    form,
    .list {
        display: grid;
        min-width: 0;
        gap: 10px;
    }
    .toolbar,
    .metadata {
        display: grid;
        grid-template-columns: repeat(3, minmax(0, 1fr));
        gap: 6px;
    }
    .toolbar :global(button) {
        padding-inline: 4px;
        min-height: 34px;
    }
    .toolbar :global(.mantine-Button-section) {
        margin-inline-end: 4px;
    }
    .metadata {
        grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    form,
    .entry {
        border: 1px solid var(--mantine-color-default-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
    }
    form {
        padding: 10px;
    }
    .row,
    .pick {
        display: flex;
        align-items: center;
        justify-content: space-between;
        min-width: 0;
    }
    .list {
        gap: 6px;
        max-height: 15rem;
        overflow: auto;
    }
    .entry {
        padding-inline-end: 6px;
    }
    .entry.active {
        border-color: var(--selection);
    }
    .pick {
        flex: 1;
        justify-content: flex-start;
        gap: 10px;
        border: none;
        text-align: start;
        padding: 8px 10px;
        color: inherit;
        background: transparent;
        border-radius: inherit;
    }
    .pick:hover {
        background: color-mix(in srgb, var(--selection) 8%, transparent);
    }
    .swatch {
        flex: none;
        display: grid;
        place-items: center;
        width: 30px;
        height: 30px;
        border-radius: 8px;
        border: 3px solid currentColor;
    }
    .credit {
        display: grid;
        min-width: 0;
        font-weight: 600;
        overflow-wrap: anywhere;
    }
    p,
    small {
        margin: 0;
        font-size: var(--mantine-font-size-xs);
        color: var(--mantine-color-dimmed);
        font-weight: 400;
    }
    [role="alert"] {
        color: var(--mantine-color-text);
    }
    @media (max-width: 24rem) {
        .toolbar :global(.mantine-Button-section) {
            display: none;
        }
        .metadata {
            grid-template-columns: 1fr;
        }
    }
</style>
