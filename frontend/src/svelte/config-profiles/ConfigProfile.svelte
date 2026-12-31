<script lang="ts">
    import { OPEN_ENTITY, ROUTES } from '@shared/constants/routes'
    import { createQuery } from '@tanstack/svelte-query'
    import CodeEditor from '../editor/CodeEditor.svelte'
    import EditorFrame from '../editor/EditorFrame.svelte'
    import { locale } from '../i18n.svelte'
    import RouteLoading from '../RouteLoading.svelte'
    import { navigate, route } from '../router'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import Button from '../ui/Button.svelte'
    import CopyEntityAction from '../ui/CopyEntityAction.svelte'
    import HelpDrawer from '../ui/HelpDrawer.svelte'
    import PageHeader from '../ui/PageHeader.svelte'
    import QueryError from '../ui/QueryError.svelte'
    import ConfigApplyStatus from './ConfigApplyStatus.svelte'
    import { computedProfileQuery, profileQuery, snippetsQuery } from './queries'
    import Snippets from './Snippets.svelte'
    import TemplateEditor from './TemplateEditor.svelte'
    import { catalogQuery, type Selection } from './templates'
    import XrayEditor from './XrayEditor.svelte'

    const catalog = createQuery(() => catalogQuery)
    let selection = $state<Selection>()
    let computed = $state(false)
    const profile = createQuery(() =>
        profileQuery(route.params['uuid'] ?? route.params['id'] ?? '')
    )
    const binding = $derived(catalog.data?.profiles.find((p) => p.uuid === profile.data?.uuid))
    const expanded = createQuery(() => ({
        ...computedProfileQuery(profile.data?.uuid ?? ''),
        enabled: Boolean(computed && binding?.templateUuid)
    }))
    const snippets = createQuery(() => snippetsQuery)
    // Read both query results before branching so either response can update the editor.
    let data = $derived({ profile: profile.data, snippets: snippets.data })
    let t = $derived(locale.t)
    let help = $state(false)
    let showSnippets = $state(false)

    function retry(): void {
        if (!catalog.data) void catalog.refetch()
        if (!profile.data) void profile.refetch()
        if (!snippets.data) void snippets.refetch()
    }
</script>

<svelte:head><title>{t('constants.config-profiles')} | Gowave</title></svelte:head>

<main>
    {#if data.profile && data.snippets && catalog.data}
        <PageHeader title={data.profile.name} description={data.profile.uuid} icon="TbFile">
            <CopyEntityAction entity={OPEN_ENTITY.CONFIG_PROFILE} id={data.profile.uuid} />
            <ActionIcon
                icon="TbQuestionMark"
                tone="lime"
                label={t('help-action-icon.shared.help-article')}
                onclick={() => (help = true)}
            />
            <ActionIcon
                icon="TbCode"
                tone="teal"
                label={t('snippets.drawer.widget.snippets')}
                onclick={() => (showSnippets = true)}
            />
            <ActionIcon
                icon="TbArrowBackUp"
                tone="gray"
                label={t('create-node-modal.widget.back')}
                onclick={() => void navigate(ROUTES.DASHBOARD.MANAGEMENT.CONFIG_PROFILES)}
            />
        </PageHeader>
        {#key data.profile.uuid}
            {#if binding?.templateUuid}
                {const template = $derived(
                    catalog.data.templates.find((item) => item.uuid === binding?.templateUuid)
                )}
                {const vars = $derived(
                    catalog.data.variables.find((item) => item.uuid === binding?.variablesUuid)
                )}
                <div class="button-row">
                    {#if template}
                        <Button
                            onclick={() =>
                                (selection = {
                                    kind: 'template',
                                    uuid: template.uuid,
                                    name: template.name
                                })}
                            >{t('profile-template.template')} · {template.name}</Button
                        >
                    {/if}
                    {#if vars}
                        <Button
                            onclick={() =>
                                (selection = {
                                    kind: 'variables',
                                    uuid: vars.uuid,
                                    name: vars.name
                                })}
                            >{t('profile-template.variables')} · {vars.name}</Button
                        >
                    {/if}
                    <Button
                        color="teal"
                        variant="light"
                        onclick={() => {
                            if (binding)
                                selection = {
                                    kind: 'profile',
                                    uuid: binding.uuid,
                                    name: binding.name
                                }
                        }}
                        >{t('profile-template.links')}</Button
                    >
                </div>
                <EditorFrame>
                    {#snippet children()}
                        {#if computed && expanded.isPending}
                            <RouteLoading compact />
                        {:else if computed && expanded.error}
                            <QueryError
                                message={expanded.error.message}
                                pending={expanded.isFetching}
                                retry={() => void expanded.refetch()}
                            />
                        {:else}
                            <CodeEditor
                                language="json"
                                modelUri={`gowave-rendered://profile/${binding.uuid}`}
                                label={binding.name}
                                value={JSON.stringify(
                                    computed ? expanded.data?.config : data.profile?.config,
                                    null,
                                    2
                                ) ?? ''}
                                readOnly
                                onchange={() => {}}
                            />
                        {/if}
                    {/snippet}
                    {#snippet status()}
                        {#if binding}
                            <ConfigApplyStatus profileUuid={binding.uuid} />
                        {/if}
                    {/snippet}
                    {#snippet actions()}
                        <Button onclick={() => (computed = !computed)}
                            >{computed ? 'JSON' : t('profile-template.computed')}</Button
                        >
                    {/snippet}
                </EditorFrame>
            {:else}
                <XrayEditor
                    profile={data.profile}
                    snippets={data.snippets.snippets}
                    link={() => {
                        if (binding)
                            selection = { kind: 'profile', uuid: binding.uuid, name: binding.name }
                    }}
                />
            {/if}
        {/key}
    {:else if profile.error || snippets.error || catalog.error}
        <QueryError
            message={profile.error?.message ??
                snippets.error?.message ??
                catalog.error?.message ??
                t('common.message.error')}
            pending={profile.isFetching || snippets.isFetching || catalog.isFetching}
            {retry}
        />
    {:else}
        <RouteLoading label={t('common.message.loading')} />
    {/if}
</main>
{#if selection && catalog.data}
    <TemplateEditor {selection} catalog={catalog.data} close={() => (selection = undefined)} />
{/if}
{#if help}
    <HelpDrawer screen="PAGE_CONFIG_PROFILES" close={() => (help = false)} />
{/if}
{#if showSnippets}
    <Snippets close={() => (showSnippets = false)} />
{/if}

<style>
    main {
        display: grid;
        gap: var(--mantine-spacing-md);
        min-width: 0;
    }
</style>
