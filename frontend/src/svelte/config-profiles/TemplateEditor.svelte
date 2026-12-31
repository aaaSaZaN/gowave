<script lang="ts">
    import { diagnoseXray } from '@shared/utils/xray/diagnostics'
    import {
        getXrayChecker,
        getXrayValidatorState,
        startXrayValidator,
        subscribeXrayValidator
    } from '@shared/utils/xray/validator'
    import { onMount } from 'svelte'
    import CodeEditor from '../editor/CodeEditor.svelte'
    import UnsavedChanges from '../editor/UnsavedChanges.svelte'
    import { hostsKey } from '../hosts/queries'
    import { locale } from '../i18n.svelte'
    import { nodesQuery } from '../nodes/queries'
    import { queryClient } from '../query-client'
    import RouteLoading from '../RouteLoading.svelte'
    import Button from '../ui/Button.svelte'
    import Checkbox from '../ui/Checkbox.svelte'
    import { useConfirmation } from '../ui/confirmation'
    import EntityCount from '../ui/EntityCount.svelte'
    import Overlay from '../ui/Overlay.svelte'
    import SelectField from '../ui/SelectField.svelte'
    import TextInput from '../ui/TextInput.svelte'
    import CheckerStatus, { type XrayCheck } from './CheckerStatus.svelte'
    import ConfigApplyStatus from './ConfigApplyStatus.svelte'
    import ConfigDiff from './ConfigDiff.svelte'
    import { formatConfig } from './mask-config'
    import { targets } from './profile-usage'
    import TemplateEditor from './TemplateEditor.svelte'
    import {
        type Catalog,
        type Draft,
        makeDraft,
        type Plan,
        render,
        type Selection,
        type SourceKind
    } from './templates'

    let {
        selection,
        catalog,
        close,
        created
    }: {
        selection: Selection
        catalog: Catalog
        close: () => void
        created?: (id: string) => void
    } = $props()
    const t = $derived(locale.t)
    const id = $props.id()
    const confirm = useConfirmation()
    let draft = $state<Draft>()
    let initial = $state('')
    let child = $state<SourceKind>()
    let error = $state('')
    let requesting = $state(false)
    let saved = $state(false)
    let checked = $state.raw<{ plan: Plan; snapshot: string }>()
    let current = $derived(
        saved || checked?.snapshot === JSON.stringify(draft) ? checked?.plan : undefined
    )
    let dirty = $derived(Boolean(draft && !saved && initial !== JSON.stringify(draft)))
    let nodes = $derived(current ? targets(current.profiles) : [])
    const disabledNodes = $derived(nodes.filter((node) => node.disabled).length)
    const activeNodes = $derived(nodes.length - disabledNodes)
    let active = $state(0)
    let profile = $derived(current?.profiles[active])
    let mode = $state<'config' | 'computed' | 'diff'>('diff')
    let reveal = $state(false)
    let removal = $state(false)
    let anyway = $state(false)
    let checks = $state<XrayCheck[]>([])
    let validator = $state(getXrayValidatorState())
    const loading = $derived(validator.status === 'idle' || validator.status === 'loading')
    const checking = $derived(
        validator.status === 'ready' && checks.length < (current?.profiles.length ?? 0)
    )
    const busy = $derived(requesting || checking)
    const errors = $derived(checks.filter((result) => result.error !== null).length)
    const firstError = $derived(checks.findIndex((result) => result.error !== null))
    const override = $derived(errors > 0 || (validator.status === 'failed' && Boolean(profile)))
    const canApply = $derived(
        current &&
            !busy &&
            !saved &&
            (!profile || !loading) &&
            (!current.destructive || removal) &&
            (!override || anyway)
    )
    let output = $state<HTMLElement>()
    const title = $derived(
        selection.kind === 'template'
            ? t('profile-template.template')
            : selection.kind === 'variables'
              ? t('profile-template.variables')
              : t('profile-template.link')
    )
    const detach = $derived(
        Boolean(
            selection.uuid &&
                draft?.kind === 'profile' &&
                !draft.templateUuid &&
                catalog.profiles.find((p) => p.uuid === selection.uuid)?.templateUuid
        )
    )

    onMount(() => {
        startXrayValidator()
        void makeDraft(selection, catalog)
            .then((value) => {
                initial = JSON.stringify(value)
                draft = value
            })
            .catch(report)
        return subscribeXrayValidator((value) => {
            validator = value
        })
    })

    $effect(() => {
        // A retry may finish while edits temporarily hide the matching preview.
        if (validator.status === 'ready' && current?.profiles.length && !checks.length) {
            anyway = false
            void checkProfiles(current)
        }
    })

    function report(reason: unknown): void {
        error = reason instanceof Error ? reason.message : String(reason)
    }

    async function cancel(): Promise<void> {
        if (
            !dirty ||
            (await confirm(
                t(
                    'config-editor.widget.your-changes-will-be-lost-if-you-leave-this-page-without-saving'
                )
            ))
        )
            close()
    }

    async function preview(): Promise<void> {
        if (!draft || busy) return
        requesting = true
        error = ''
        checked = undefined
        checks = []
        removal = false
        anyway = false
        reveal = false
        active = 0
        try {
            const snapshot = JSON.stringify(draft)
            const plan = await render(draft)
            checked = { plan, snapshot }
            active = Math.max(
                0,
                plan.profiles.findIndex((p) => p.changed)
            )
            mode = selection.uuid && plan.profiles[active]?.changed ? 'diff' : 'config'
        } catch (reason) {
            report(reason)
        } finally {
            requesting = false
        }
    }

    async function checkProfiles(plan: Plan): Promise<void> {
        for (const entry of plan.profiles) {
            let error: string | null
            try {
                error = diagnoseXray(
                    JSON.stringify(entry.computed),
                    new Map(),
                    getXrayChecker().validate
                ).error
            } catch (reason) {
                error = reason instanceof Error ? reason.message : String(reason)
            }
            checks.push({ error, time: new Date().toTimeString().slice(0, 8) })
            if (checks.length % 4 === 0 && checks.length < plan.profiles.length)
                await new Promise<void>((resolve) => setTimeout(resolve, 0))
        }
    }

    function selectProfile(index: number): void {
        active = index
        output?.scrollIntoView({ block: 'nearest' })
    }

    async function apply(): Promise<void> {
        if (!draft || !current || !canApply) return
        requesting = true
        error = ''
        try {
            const result = await render(draft, current.token, removal)
            checked = { plan: result, snapshot: JSON.stringify(draft) }
            saved = true
            await Promise.all(
                [['configProfiles'], hostsKey, nodesQuery.queryKey, ['internalSquads']].map(
                    (queryKey) => queryClient.invalidateQueries({ queryKey })
                )
            )
            created?.(result.uuid)
        } catch (reason) {
            report(reason)
        } finally {
            requesting = false
        }
    }

    function options(records: Catalog['templates']) {
        return records.map((item) => ({ label: item.name, value: item.uuid }))
    }
</script>

<UnsavedChanges {dirty} />
<Overlay
    {title}
    subtitle={selection.name}
    icon="TbCode"
    width={1180}
    preventClose={busy || dirty}
    {close}
>
    <div class="workflow">
        {#if draft}
            {const linking = $derived(draft.kind === 'profile')}
            {const locked = $derived(busy || saved)}
            <div class="fields">
                {#if !linking || !draft.uuid}
                    <TextInput
                        label={t('common.field.name')}
                        required
                        disabled={locked}
                        bind:value={draft.name}
                        maxlength={linking ? 30 : 64}
                    />
                {/if}
                {#if linking}
                    <div class="picker">
                        <SelectField
                            label={t('profile-template.template')}
                            placeholder={t('profile-template.template')}
                            options={options(catalog.templates)}
                            clearable={false}
                            disabled={locked}
                            bind:value={draft.templateUuid}
                        />
                        <Button
                            aria-label={t('profile-template.template')}
                            disabled={locked}
                            onclick={() => (child = 'template')}
                            >+</Button
                        >
                    </div>
                    <div class="picker">
                        <SelectField
                            label={t('profile-template.variables')}
                            placeholder={'{}'}
                            options={options(catalog.variables)}
                            disabled={locked}
                            bind:value={draft.variablesUuid}
                        />
                        <Button
                            aria-label={t('profile-template.variables')}
                            disabled={locked}
                            onclick={() => (child = 'variables')}
                            >+</Button
                        >
                    </div>
                {/if}
            </div>
            {#if linking &&
                selection.uuid &&
                catalog.profiles.find((p) => p.uuid === selection.uuid)?.templateUuid}
                {#if detach}
                    <p>{t('profile-template.detach-help')}</p>
                {:else}
                    <Button
                        disabled={locked}
                        onclick={() => {
                            if (draft) {
                                draft.templateUuid = ''
                                draft.variablesUuid = ''
                            }
                        }}
                        >{t('profile-template.detach')}</Button
                    >
                {/if}
            {/if}
            {#if !linking}
                <p>
                    {draft.kind === 'template'
                        ? t('profile-template.help')
                        : t('profile-template.vars-help')}
                </p>
            {/if}
            <div class="panes">
                {#if !linking}
                    <div class="editor">
                        <CodeEditor
                            language={draft.kind === 'template' ? 'gowave-template' : 'json'}
                            label={title}
                            modelUri={`gowave-template://source/${id}`}
                            value={draft.source}
                            readOnly={locked}
                            onchange={(text) => {
                                if (draft) draft.source = text
                            }}
                        />
                    </div>
                {/if}
                {#if current && profile}
                    <section class="output" aria-label={profile.name} bind:this={output}>
                        <div class="button-row">
                            <Button
                                size="compact-xs"
                                aria-pressed={mode === 'config'}
                                variant={mode === 'config' ? 'filled' : 'default'}
                                onclick={() => (mode = 'config')}
                                >JSON</Button
                            >
                            <Button
                                size="compact-xs"
                                aria-pressed={mode === 'computed'}
                                variant={mode === 'computed' ? 'filled' : 'default'}
                                onclick={() => (mode = 'computed')}
                                >{t('profile-template.computed')}</Button
                            >
                            <Button
                                size="compact-xs"
                                aria-pressed={mode === 'diff'}
                                variant={mode === 'diff' ? 'filled' : 'default'}
                                onclick={() => (mode = 'diff')}
                                >{t('profile-template.diff')}</Button
                            >
                            <Checkbox bind:checked={reveal} label={t('profile-template.reveal')} />
                            {#if current.profiles.length > 1}
                                <strong class="preview-profile" title={profile.name}
                                    >{profile.name}</strong
                                >
                            {/if}
                        </div>
                        <div class="editor">
                            {#if mode === 'diff'}
                                {#key profile.uuid + reveal}
                                    <ConfigDiff
                                        before={formatConfig(profile.before, reveal)}
                                        after={formatConfig(profile.config, reveal)}
                                    />
                                {/key}
                            {:else}
                                <CodeEditor
                                    language="json"
                                    modelUri={`gowave-template://preview/${id}`}
                                    label={profile.name}
                                    value={formatConfig(profile[mode], reveal)}
                                    readOnly
                                    onchange={() => {}}
                                />
                            {/if}
                            <CheckerStatus
                                {validator}
                                result={checks[active]}
                                retry={startXrayValidator}
                            />
                        </div>
                    </section>
                {/if}
            </div>
            {#if !current && validator.status !== 'ready'}
                <CheckerStatus {validator} retry={startXrayValidator} />
            {/if}
            {#if current}
                {#if current.profiles.length}
                    <div class="summary">
                        {#if !saved}
                            <EntityCount
                                icon="XrayLogo"
                                tone="blue"
                                label={t('profile-template.changed')}
                                value={`${current.profiles.filter((item) => item.changed).length}/${current.profiles.length}`}
                                showLabel
                            />
                            <EntityCount
                                icon="PiCpu"
                                tone={activeNodes ? 'teal' : 'gray'}
                                label={t('profile-template.active-nodes')}
                                value={activeNodes}
                                showLabel
                            />
                            <EntityCount
                                icon="TbPower"
                                tone="gray"
                                label={t('profile-template.disabled')}
                                value={disabledNodes}
                                showLabel
                            />
                        {/if}
                        {#if current.profiles.length > 1}
                            <span role="status">
                                {t('profile-template.checked', {
                                    completed: checks.length,
                                    total: current.profiles.length
                                })}
                                · {t('profile-template.errors', { errors })}
                            </span>
                            {#if checking}
                                <progress
                                    value={checks.length}
                                    max={current.profiles.length}
                                    aria-label="Gowave Checker"
                                ></progress>
                            {/if}
                            {#if current.profiles[firstError] && active !== firstError}
                                <Button
                                    size="compact-xs"
                                    color="red"
                                    variant="light"
                                    onclick={() => selectProfile(firstError)}
                                >
                                    {t('profile-template.show-error', {
                                        name: current.profiles[firstError].name
                                    })}
                                </Button>
                            {/if}
                        {/if}
                    </div>
                    <div class="profiles">
                        {#each current.profiles as item, i (item.uuid)}
                            {const result = $derived(checks[i])}
                            {const selected = $derived(item.nodes.filter((node) => node.selected))}
                            <div class={['entry', { chosen: active === i }]}>
                                {#if current.profiles.length > 1}
                                    <Button
                                        color={!result ? 'gray' : result.error ? 'red' : 'teal'}
                                        variant="light"
                                        aria-pressed={active === i}
                                        onclick={() => selectProfile(i)}
                                        >{item.name}</Button
                                    >
                                {:else}
                                    <strong>{item.name}</strong>
                                {/if}
                                <span
                                    >{item.changed
                                        ? t('profile-template.changed')
                                        : t('profile-template.same')}</span
                                >
                                {#if !result && current.profiles.length > 1}
                                    <span>{t('profile-template.not-checked')}</span>
                                {/if}
                                {#if selected.length}
                                    <details>
                                        <summary>
                                            {t('profile-template.nodes')}
                                            {selected.length}
                                        </summary>
                                        {#each selected as node}
                                            <div>
                                                {node.name}
                                                {node.disabled
                                                    ? t('profile-template.disabled')
                                                    : ''}
                                            </div>
                                        {/each}
                                    </details>
                                {/if}
                                {#if result?.error && active !== i}
                                    <code role="alert">{result.error}</code>
                                {/if}
                                {#if item.removed.length}
                                    <div role="alert">
                                        <strong
                                            >{t('profile-template.removed')}
                                            {item.removed.join(', ')}</strong
                                        >
                                        {#if item.hosts.length}
                                            <div>
                                                {t('profile-template.hosts')}
                                                {item.hosts.join(', ')}
                                            </div>
                                        {/if}
                                        {#if item.squads.length}
                                            <div>
                                                {t('constants.internal-squads')} ·
                                                {item.squads.join(', ')}
                                            </div>
                                        {/if}
                                    </div>
                                {/if}
                            </div>
                        {/each}
                    </div>
                {:else}
                    <p role="status">{t('profile-template.unlinked')}</p>
                {/if}
                {#if !saved}
                    {#if current.destructive}
                        <Checkbox bind:checked={removal} label={t('profile-template.confirm')} />
                    {/if}
                    {#if override}
                        <Checkbox
                            bind:checked={anyway}
                            label={t('config-editor-actions.feature.save-anyway-description')}
                        />
                    {/if}
                {:else}
                    <strong role="status">{t('profile-template.saved')}</strong>
                    {#if current.operation && activeNodes}
                        <ConfigApplyStatus plan={current} />
                    {/if}
                {/if}
            {/if}
        {:else if !error}
            <RouteLoading compact />
        {/if}
        {#if error}
            <p role="alert">{error}</p>
        {/if}
        <div class="button-row">
            <Button disabled={busy} onclick={() => void cancel()}
                >{saved ? t('common.action.close') : t('common.action.cancel')}</Button
            >
            {#if draft && !saved}
                <Button
                    disabled={busy ||
                        !draft.name.trim() ||
                        (draft.kind === 'profile' && !draft.templateUuid && !detach) ||
                        loading}
                    pending={requesting && !current}
                    onclick={() => void preview()}
                    >{t('profile-template.preview')}</Button
                >
                {#if current}
                    <Button
                        variant="filled"
                        color="teal"
                        pending={requesting}
                        disabled={!canApply}
                        onclick={() => void apply()}
                        >{t('profile-template.apply')}</Button
                    >
                {/if}
            {/if}
        </div>
    </div>
</Overlay>
{#if child}
    <TemplateEditor
        selection={{ kind: child }}
        {catalog}
        close={() => (child = undefined)}
        created={(value) => {
            if (draft) {
                if (child === 'template') draft.templateUuid = value
                else draft.variablesUuid = value
            }
            child = undefined
        }}
    />
{/if}

<style>
    .workflow,
    .output {
        display: grid;
        min-width: 0;
        gap: var(--mantine-spacing-sm);
    }
    .fields,
    .panes {
        display: grid;
        grid-auto-flow: column;
        grid-auto-columns: minmax(0, 1fr);
        gap: var(--mantine-spacing-sm);
    }
    .picker {
        display: grid;
        grid-template-columns: minmax(0, 1fr) auto;
        align-items: end;
        gap: 6px;
    }
    .editor {
        display: flex;
        flex-direction: column;
        min-width: 0;
        height: clamp(240px, 38dvh, 520px);
        overflow: hidden;
        border: 1px solid var(--gw-border);
        border-radius: var(--mantine-radius-md);
    }
    .output {
        grid-template-rows: auto minmax(240px, 1fr);
        scroll-margin-block-start: 5rem;
    }
    .preview-profile {
        flex: 1 1 6rem;
        min-width: 0;
        align-self: center;
        overflow: hidden;
        font-size: var(--mantine-font-size-sm);
        text-align: end;
        text-overflow: ellipsis;
        white-space: nowrap;
    }
    .output .editor {
        /* Let the pane size the editor even when diagnostics contain long messages. */
        contain: size;
        height: auto;
    }
    .panes:has(.output:only-child) .editor {
        height: 36dvh;
    }
    .summary,
    .entry {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: var(--mantine-spacing-sm);
    }
    .summary:empty {
        display: none;
    }
    .profiles {
        max-height: 24dvh;
        overscroll-behavior: contain;
        overflow: auto;
    }
    .entry {
        padding: 6px;
        overflow-wrap: anywhere;
        border-bottom: 1px solid var(--gw-border);
    }
    .entry :global(button),
    .summary :global(button) {
        max-width: 100%;
    }
    .chosen {
        background: var(--gw-raised-bg);
    }
    summary {
        cursor: pointer;
    }
    [role="alert"] {
        color: var(--mantine-color-red-6);
        overflow-wrap: anywhere;
    }
    code,
    [role="alert"] {
        flex-basis: 100%;
    }
    p {
        margin: 0;
    }
    @media (max-width: 48em) {
        .fields,
        .panes {
            grid-auto-flow: row;
        }
        .editor,
        .output .editor {
            height: 34dvh;
        }
    }
</style>
