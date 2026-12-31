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
    import Overlay from '../ui/Overlay.svelte'
    import SelectField from '../ui/SelectField.svelte'
    import TextInput from '../ui/TextInput.svelte'
    import ConfigApplyStatus from './ConfigApplyStatus.svelte'
    import ConfigDiff from './ConfigDiff.svelte'
    import { formatConfig } from './mask-config'
    import TemplateEditor from './TemplateEditor.svelte'
    import {
        type Catalog,
        type Draft,
        makeDraft,
        type Plan,
        render,
        type Selection,
        type SourceKind,
        targets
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
    let busy = $state(false)
    let saved = $state(false)
    let checked = $state.raw<{ plan: Plan; snapshot: string }>()
    let current = $derived(
        saved || checked?.snapshot === JSON.stringify(draft) ? checked?.plan : undefined
    )
    let dirty = $derived(Boolean(draft && !saved && initial !== JSON.stringify(draft)))
    let nodes = $derived(current ? targets(current) : [])
    let active = $state(0)
    let profile = $derived(current?.profiles[active])
    let mode = $state<'config' | 'computed' | 'diff'>('diff')
    let reveal = $state(false)
    let removal = $state(false)
    let anyway = $state(false)
    let progress = $state(0)
    let warnings = $state<string[]>([])
    let validator = $state(getXrayValidatorState())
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
        busy = true
        error = ''
        checked = undefined
        warnings = []
        progress = 0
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
            for (const entry of plan.profiles) {
                let warning: string | null
                try {
                    warning = diagnoseXray(
                        JSON.stringify(entry.computed),
                        new Map(),
                        getXrayChecker().validate
                    ).error
                } catch (reason) {
                    warning = reason instanceof Error ? reason.message : String(reason)
                }
                warnings.push(warning ?? '')
                progress++
                if (progress % 4 === 0) await new Promise<void>((resolve) => setTimeout(resolve, 0))
            }
        } catch (reason) {
            report(reason)
        } finally {
            busy = false
        }
    }

    async function apply(): Promise<void> {
        if (!draft || !current || busy || saved) return
        busy = true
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
            busy = false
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
                    <div class="output">
                        <div class="button-row">
                            <Button
                                size="compact-xs"
                                variant={mode === 'config' ? 'filled' : 'default'}
                                onclick={() => (mode = 'config')}
                                >JSON</Button
                            >
                            <Button
                                size="compact-xs"
                                variant={mode === 'computed' ? 'filled' : 'default'}
                                onclick={() => (mode = 'computed')}
                                >{t('profile-template.computed')}</Button
                            >
                            <Button
                                size="compact-xs"
                                variant={mode === 'diff' ? 'filled' : 'default'}
                                onclick={() => (mode = 'diff')}
                                >{t('profile-template.diff')}</Button
                            >
                            <Checkbox bind:checked={reveal} label={t('profile-template.reveal')} />
                        </div>
                        <div class="editor">
                            {#if mode === 'diff'}
                                {#key profile.name + reveal}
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
                        </div>
                    </div>
                {/if}
            </div>
            {#if current}
                {#if current.profiles.length}
                    <div class="summary" role="status">
                        <strong
                            >{t('profile-template.changed')}
                            {current.profiles.filter((p) => p.changed).length}/{current.profiles
                                .length}</strong
                        >
                        <span
                            >{t('profile-template.nodes')}
                            {nodes.filter((n) => !n.disabled).length}</span
                        >
                        <span
                            >{t('profile-template.disabled')}
                            {nodes.filter((n) => n.disabled).length}</span
                        >
                        <span
                            >{t('profile-template.valid')}
                            {warnings.filter((message) => !message).length}/{current.profiles
                                .length}</span
                        >
                    </div>
                    {#if busy && progress < current.profiles.length}
                        <progress value={progress} max={current.profiles.length}></progress>
                    {/if}
                    <div class="profiles">
                        {#each current.profiles as item, i (item.name)}
                            <div class={['entry', { chosen: active === i }]}>
                                <Button
                                    color={warnings[i] ? 'red' : 'teal'}
                                    variant="light"
                                    onclick={() => (active = i)}
                                    >{item.name}</Button
                                >
                                <span
                                    >{item.changed
                                        ? t('profile-template.changed')
                                        : t('profile-template.same')}</span
                                >
                                {#if item.nodes.some((node) => node.selected)}
                                    <details>
                                        <summary>
                                            {t('profile-template.nodes')}
                                            {item.nodes.filter((node) => node.selected).length}
                                        </summary>
                                        {#each item.nodes.filter((node) => node.selected) as node}
                                            <div>
                                                {node.name}
                                                {node.disabled
                                                    ? t('profile-template.disabled')
                                                    : ''}
                                            </div>
                                        {/each}
                                    </details>
                                {/if}
                                {#if warnings[i]}
                                    <code role="alert">{warnings[i]}</code>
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
                                            <div>Internal Squads · {item.squads.join(', ')}</div>
                                        {/if}
                                    </div>
                                {/if}
                            </div>
                        {/each}
                    </div>
                {:else}
                    <p>{t('profile-template.unlinked')}</p>
                {/if}
                {#if !saved}
                    {#if current.destructive}
                        <Checkbox bind:checked={removal} label={t('profile-template.confirm')} />
                    {/if}
                    {#if warnings.some(Boolean)}
                        <Checkbox
                            bind:checked={anyway}
                            label={t('config-editor-actions.feature.save-anyway-description')}
                        />
                    {/if}
                {:else}
                    <strong role="status">{t('profile-template.saved')}</strong>
                    {#if current.operation}
                        <ConfigApplyStatus plan={current} />
                    {/if}
                {/if}
            {/if}
            {#if validator.status === 'loading'}
                <p role="status">Gowave Checker · {validator.progress}%</p>
            {:else if validator.status === 'failed'}
                <Button onclick={startXrayValidator}
                    >{t('common.action.try-again')} · Gowave Checker</Button
                >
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
                        validator.status === 'loading'}
                    onclick={() => void preview()}
                    >{t('profile-template.preview')}</Button
                >
                {#if current}
                    <Button
                        variant="filled"
                        color="teal"
                        pending={busy}
                        disabled={(current.destructive && !removal) ||
                            (warnings.some(Boolean) && !anyway)}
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
        gap: 12px;
    }
    .fields,
    .panes {
        display: grid;
        grid-auto-flow: column;
        grid-auto-columns: minmax(0, 1fr);
        gap: 12px;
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
        border-radius: 8px;
    }
    .output {
        grid-template-rows: auto 1fr;
    }
    .output .editor {
        height: auto;
        min-height: 240px;
    }
    .panes:has(.output:only-child) .editor {
        height: 36dvh;
    }
    .summary,
    .entry {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 12px;
    }
    .profiles {
        max-height: 24dvh;
        overflow: auto;
    }
    .entry {
        padding: 6px;
        border-bottom: 1px solid var(--gw-border);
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
    @media (max-width: 760px) {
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
