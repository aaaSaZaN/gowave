<script lang="ts">
    import {
        CreateConfigProfileCommand,
        DeleteConfigProfileCommand,
        ReorderConfigProfileCommand,
        SetConfigProfileTagsCommand,
        UpdateConfigProfileCommand
    } from '@remnawave/backend-contract'
    import { instance } from '@shared/api/axios'
    import { handleRequestError } from '@shared/api/helpers/handler-request-error'
    import { ROUTES } from '@shared/constants/routes'
    import { NO_TAG } from '@shared/constants/tag-filter'
    import { generateDefaultXrayConfig } from '@shared/utils/xray/default-config'
    import { createMutation, createQuery } from '@tanstack/svelte-query'
    import { ZodError } from 'zod'
    import { submitCommand } from '../commands'
    import { downloadJson } from '../download-json'
    import { locale } from '../i18n.svelte'
    import { queryClient } from '../query-client'
    import RouteLoading from '../RouteLoading.svelte'
    import { navigate, p } from '../router'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import ActionMenuItem from '../ui/ActionMenuItem.svelte'
    import Button from '../ui/Button.svelte'
    import CopyUuidMenuItem from '../ui/CopyUuidMenuItem.svelte'
    import { useConfirmation } from '../ui/confirmation'
    import EmptyState from '../ui/EmptyState.svelte'
    import EntityCard from '../ui/EntityCard.svelte'
    import EntityFormDialog from '../ui/EntityFormDialog.svelte'
    import EntitySpotlight from '../ui/EntitySpotlight.svelte'
    import EntityTagBar from '../ui/EntityTagBar.svelte'
    import { applyEntityOrder, entityOrder } from '../ui/entity-order'
    import { fieldError } from '../ui/field-error'
    import HelpDrawer from '../ui/HelpDrawer.svelte'
    import PageHeader from '../ui/PageHeader.svelte'
    import QueryError from '../ui/QueryError.svelte'
    import Tabs from '../ui/Tabs.svelte'
    import TextInput from '../ui/TextInput.svelte'
    import ProfilePreview from './ProfilePreview.svelte'
    import ProfileRelations from './ProfileRelations.svelte'
    import { sourceUsage } from './profile-usage'
    import { type Profile, profileQuery, profilesQuery } from './queries'
    import Snippets from './Snippets.svelte'
    import TemplateEditor from './TemplateEditor.svelte'
    import { catalogQuery, removeSource, type Selection, type SourceKind } from './templates'

    const catalog = createQuery(() => catalogQuery)
    let tab = $state<'profiles' | SourceKind>('profiles')
    let selection = $state<Selection>()
    let sourceError = $state('')
    const bindings = $derived(new Map(catalog.data?.profiles.map((p) => [p.uuid, p])))
    const templateNames = $derived(
        new Map(catalog.data?.templates.map((item) => [item.uuid, item.name]))
    )
    const variableNames = $derived(
        new Map(catalog.data?.variables.map((item) => [item.uuid, item.name]))
    )
    const records = $derived(tab === 'template' ? catalog.data?.templates : catalog.data?.variables)

    function sourceLabel(uuid: string): string {
        const binding = bindings.get(uuid)
        if (!binding?.templateUuid) return ''
        const template = templateNames.get(binding.templateUuid)
        const variables = binding.variablesUuid && variableNames.get(binding.variablesUuid)
        return `Go · ${template ?? ''} ${variables ?? ''}`.trim()
    }

    async function removeRecord(
        kind: SourceKind,
        item: { uuid: string; name: string; revision: string }
    ): Promise<void> {
        if (!(await confirmAction(`${t('common.action.delete')} ${item.name}?`))) return
        sourceError = ''
        try {
            await removeSource(kind, item)
            await queryClient.invalidateQueries({ queryKey: catalogQuery.queryKey })
        } catch (reason) {
            sourceError = reason instanceof Error ? reason.message : String(reason)
        }
    }

    const confirmAction = useConfirmation()

    let showSnippets = $state(false)
    let relations = $state<{ uuid: string; mode: 'nodes' | 'inbounds' }>()
    let preview = $state<{ uuid: string; computed: boolean }>()
    let renameUuid = $state('')
    let renameDialog = $state<ReturnType<typeof EntityFormDialog>>()
    let renameOpen = $state(false)
    let renameName = $state('')
    let helpOpen = $state(false)
    let tag = $state('')
    let tagsDialog = $state<ReturnType<typeof EntityFormDialog>>()
    let tagsOpen = $state(false)
    let tagDraft = $state('')
    let tagUuid = $state('')
    let tagsError = $state('')
    let savingTags = $state(false)
    let reorderError = $state('')
    let name = $state('')
    let creating = $state(false)
    let t = $derived(locale.t)

    const profiles = createQuery(() => profilesQuery)
    let ordered = $derived(profiles.data?.configProfiles ?? [])
    const { drag, pendingOrder } = entityOrder(() => ordered, reorderProfile)
    const reordering = $derived(Boolean($pendingOrder))
    const reorderable = $derived(!tag && ordered.length > 1)
    const usage = $derived(
        sourceUsage(tab === 'template' ? 'template' : 'variables', bindings, ordered)
    )

    let relationsProfile = $derived(ordered.find((profile) => profile.uuid === relations?.uuid))
    let previewProfile = $derived(ordered.find((profile) => profile.uuid === preview?.uuid))
    let shown = $derived(
        applyEntityOrder(ordered, $pendingOrder).filter(
            (profile) =>
                !tag || (tag === NO_TAG ? !profile.tags.length : profile.tags.includes(tag))
        )
    )

    async function reorderProfile(items: Profile[]): Promise<void> {
        if (tag || shown.length !== ordered.length) return
        reorderError = ''
        try {
            const response = await submitCommand(ReorderConfigProfileCommand, {
                items: items.map(({ uuid }, viewPosition) => ({ uuid, viewPosition }))
            })
            queryClient.setQueryData(profilesQuery.queryKey, response)
        } catch (error) {
            reorderError = error instanceof Error ? error.message : String(error)
        }
    }

    function showPreview(uuid: string, computed: boolean): void {
        preview = { uuid, computed }
    }

    function editTags(profile: (typeof ordered)[number]): void {
        tagUuid = profile.uuid
        tagDraft = profile.tags.join(', ')
        tagsError = ''
        tagsOpen = true
    }

    async function saveTags(): Promise<void> {
        if (savingTags) return
        const tags = [
            ...new Set(
                tagDraft
                    .split(',')
                    .map((value) => value.trim().toUpperCase())
                    .filter(Boolean)
            )
        ]
        savingTags = true
        tagsError = ''
        try {
            await submitCommand(SetConfigProfileTagsCommand, { uuid: tagUuid, tags })
            await queryClient.invalidateQueries({ queryKey: ['configProfiles'] })
            if (tag && tag !== NO_TAG && !ordered.some((profile) => profile.tags.includes(tag)))
                tag = ''
            tagsDialog?.dismiss()
        } catch (error) {
            tagsError =
                error instanceof ZodError
                    ? (error.issues[0]?.message ?? error.message)
                    : error instanceof Error
                      ? error.message
                      : String(error)
        } finally {
            savingTags = false
        }
    }

    const createProfile = createMutation(() => ({
        mutationFn: (value: string) =>
            submitCommand(CreateConfigProfileCommand, {
                name: value,
                config: generateDefaultXrayConfig()
            }),
        onSuccess: async (profile) => {
            creating = false
            await queryClient.invalidateQueries({ queryKey: ['configProfiles'] })
            await navigate(ROUTES.DASHBOARD.MANAGEMENT.CONFIG_PROFILE_BY_UUID, {
                params: { uuid: profile.uuid }
            })
        }
    }))

    const renameProfile = createMutation(() => ({
        mutationFn: ({ uuid, name }: { uuid: string; name: string }) =>
            submitCommand(UpdateConfigProfileCommand, { uuid, name }),
        onSuccess: async (profile) => {
            queryClient.setQueryData(profileQuery(profile.uuid).queryKey, profile)
            await queryClient.invalidateQueries({ queryKey: ['configProfiles'] })
            renameDialog?.dismiss()
        }
    }))

    function startRename(profile: Profile): void {
        renameProfile.reset()
        renameUuid = profile.uuid
        renameName = profile.name
        renameOpen = true
    }

    const removeProfile = createMutation(() => ({
        mutationFn: (uuid: string) => {
            const command = DeleteConfigProfileCommand
            const params = command.RequestParamSchema.parse({ uuid })
            return instance
                .request({
                    url: command.url(params.uuid),
                    method: command.endpointDetails.REQUEST_METHOD
                })
                .catch(handleRequestError)
        },
        onSuccess: () => queryClient.invalidateQueries({ queryKey: ['configProfiles'] })
    }))

    function startCreate(): void {
        createProfile.reset()
        name = ''
        creating = true
    }
</script>

<svelte:head><title>{t('constants.config-profiles')} | Gowave</title></svelte:head>

<main class="profiles-page">
    {#if profiles.isPending}
        <RouteLoading label={t('common.message.loading')} />
    {:else}
        <PageHeader title={t('constants.config-profiles')} icon="XrayLogo">
            <ActionIcon
                icon="TbQuestionMark"
                tone="lime"
                label={t('help-action-icon.shared.help-article')}
                onclick={() => (helpOpen = true)}
            />
            <EntitySpotlight
                icon="XrayLogo"
                items={ordered.map(({ uuid, name, inbounds, nodes }) => ({
                    id: uuid,
                    name,
                    badges: [
                        { icon: 'PiTag', count: inbounds.length, tone: 'blue' },
                        { icon: 'PiCpu', count: nodes.length, tone: nodes.length ? 'teal' : 'gray' }
                    ],
                    href: p(ROUTES.DASHBOARD.MANAGEMENT.CONFIG_PROFILE_BY_UUID, {
                        params: { uuid }
                    })
                }))}
            />
            <ActionIcon
                icon="TbCode"
                tone="teal"
                label={t('snippets.drawer.widget.title')}
                onclick={() => (showSnippets = true)}
            />
            <ActionIcon
                icon="TbRefresh"
                tone="cyan"
                label={t('common.action.update')}
                pending={profiles.isFetching || catalog.isFetching}
                onclick={() => {
                    void profiles.refetch()
                    void catalog.refetch()
                }}
            />
            <ActionIcon
                icon="TbPlus"
                tone="teal"
                label={t('common.action.create')}
                onclick={() => {
                    if (tab === 'profiles') startCreate()
                    else selection = { kind: tab }
                }}
            />
        </PageHeader>
        {#if helpOpen}
            <HelpDrawer screen="PAGE_CONFIG_PROFILES" close={() => (helpOpen = false)} />
        {/if}
        <Tabs
            id="profile-tabs"
            label={t('constants.config-profiles')}
            selected={tab}
            compact
            items={[
                { id: 'profiles', label: t('constants.config-profiles'), icon: 'XrayLogo' },
                { id: 'template', label: t('profile-template.templates'), icon: 'TbCode' },
                { id: 'variables', label: t('profile-template.variables'), icon: 'TbFile' },
                { id: 'snippets', label: t('snippets.drawer.widget.snippets'), icon: 'TbCode' }
            ]}
            onselect={(next) => {
                if (next === 'snippets') showSnippets = true
                else {
                    tab = next
                    sourceError = ''
                }
            }}
        />
        <div
            class="profile-content"
            id={`profile-tabs-panel-${tab}`}
            role="tabpanel"
            aria-labelledby={`profile-tabs-tab-${tab}`}
        >
            {#if catalog.error}
                <QueryError
                    message={catalog.error.message}
                    pending={catalog.isFetching}
                    retry={() => void catalog.refetch()}
                />
            {/if}
            {#if sourceError}
                <p role="alert">{sourceError}</p>
            {/if}
            {#if tab === 'profiles'}
                <EntityTagBar items={ordered} active={tag} select={(value) => (tag = value)} />
            {/if}
            {#if profiles.isError}
                <QueryError
                    message={profiles.error.message}
                    pending={profiles.isFetching}
                    retry={() => void profiles.refetch()}
                />
            {:else if tab === 'profiles'}
                {#if !shown.length}
                    <EmptyState icon="XrayLogo" label={t('common.message.nothing-found')} />
                {:else}
                    <ul class="entity-grid profile-list">
                        {#each shown as profile (profile.uuid)}
                            <EntityCard
                                compact
                                name={profile.name}
                                icon="XrayLogo"
                                active={profile.nodes.length > 0}
                                href={p(ROUTES.DASHBOARD.MANAGEMENT.CONFIG_PROFILE_BY_UUID, {
                                    params: { uuid: profile.uuid }
                                })}
                                metadata={[sourceLabel(profile.uuid), profile.tags.join(', ')]}
                                badges={[
                                    {
                                        icon: 'PiTag',
                                        label: t('common.field.inbounds'),
                                        tone: 'blue',
                                        value: profile.inbounds.length,
                                        onclick: () =>
                                            (relations = { uuid: profile.uuid, mode: 'inbounds' })
                                    },
                                    {
                                        icon: 'PiCpu',
                                        label: t('constants.nodes'),
                                        tone: profile.nodes.length ? 'teal' : 'gray',
                                        value: profile.nodes.length,
                                        onclick: () =>
                                            (relations = { uuid: profile.uuid, mode: 'nodes' })
                                    }
                                ]}
                                label={t('profile-template.profile-actions')}
                                reorder={reorderable ? drag(profile.uuid) : undefined}
                            >
                                {#snippet actions()}
                                    <ActionMenuItem
                                        icon="TbEye"
                                        onclick={() => showPreview(profile.uuid, false)}
                                    >
                                        {t('config-profiles-grid.widget.quick-view')}
                                    </ActionMenuItem>
                                    <ActionMenuItem
                                        icon="TbCpu2"
                                        onclick={() => showPreview(profile.uuid, true)}
                                    >
                                        {t('config-profile-card.widget.view-computed')}
                                    </ActionMenuItem>
                                    <ActionMenuItem
                                        icon="TbDownload"
                                        onclick={() =>
                                            downloadJson(
                                                profile.name,
                                                JSON.stringify(profile.config, null, 2)
                                            )}
                                    >
                                        {t('common.action.download')}
                                    </ActionMenuItem>
                                    <CopyUuidMenuItem uuid={profile.uuid} />
                                    <ActionMenuItem
                                        icon="PiPencil"
                                        disabled={reordering}
                                        onclick={() => startRename(profile)}
                                    >
                                        {t('common.action.rename')}
                                    </ActionMenuItem>
                                    <ActionMenuItem
                                        icon="TbTags"
                                        disabled={reordering}
                                        onclick={() => editTags(profile)}
                                    >
                                        {t('common.field.tags')}
                                    </ActionMenuItem>
                                    <ActionMenuItem
                                        icon="PiTrashDuotone"
                                        data-tone="red"
                                        disabled={removeProfile.isPending || reordering}
                                        onclick={async () => {
                                            if (
                                                await confirmAction(
                                                    `${t('common.action.delete')} ${profile.name}?`
                                                )
                                            )
                                                removeProfile.mutate(profile.uuid)
                                        }}
                                    >
                                        {t('common.action.delete')}
                                    </ActionMenuItem>
                                {/snippet}
                            </EntityCard>
                        {/each}
                    </ul>
                {/if}
            {:else if catalog.isPending}
                <RouteLoading compact />
            {:else if records?.length}
                {const kind = $derived(tab)}
                <ul class="entity-grid profile-list">
                    {#each records as item (item.uuid)}
                        {const linked = $derived(usage.get(item.uuid))}
                        {const nodeCount = $derived(linked?.nodes.size ?? 0)}
                        {const edit = () =>
                            (selection = { kind, uuid: item.uuid, name: item.name })}
                        <EntityCard
                            compact
                            name={item.name}
                            icon={kind === 'template' ? 'TbCode' : 'TbFile'}
                            active={nodeCount > 0}
                            open={edit}
                            badges={[
                                {
                                    icon: 'XrayLogo',
                                    label: t('constants.config-profiles'),
                                    tone: 'blue',
                                    value: linked?.profiles ?? 0
                                },
                                {
                                    icon: 'PiCpu',
                                    label: t('constants.nodes'),
                                    tone: nodeCount ? 'teal' : 'gray',
                                    value: nodeCount
                                }
                            ]}
                            label={t('common.action.entity-actions', { name: item.name })}
                        >
                            {#snippet actions()}
                                <ActionMenuItem icon="PiPencil" onclick={edit}
                                    >{t('common.action.edit')}</ActionMenuItem
                                >
                                <ActionMenuItem
                                    icon="PiTrashDuotone"
                                    data-tone="red"
                                    disabled={Boolean(linked)}
                                    onclick={() => void removeRecord(kind, item)}
                                >
                                    {t('common.action.delete')}
                                </ActionMenuItem>
                            {/snippet}
                        </EntityCard>
                    {/each}
                </ul>
            {:else if !catalog.error}
                <EmptyState
                    icon={tab === 'template' ? 'TbCode' : 'TbFile'}
                    label={t('common.message.nothing-found')}
                />
            {/if}
        </div>
        {#if tab === 'profiles'}
            {#if reorderError}
                <p role="alert">{reorderError}</p>
            {/if}
            {#if removeProfile.isError}
                <p role="alert">{removeProfile.error.message}</p>
            {/if}
            {#if relations && relationsProfile}
                <ProfileRelations
                    profile={relationsProfile}
                    mode={relations.mode}
                    close={() => (relations = undefined)}
                />
            {/if}
            {#if preview && previewProfile}
                <ProfilePreview
                    profile={previewProfile}
                    computed={preview.computed}
                    close={() => (preview = undefined)}
                />
            {/if}
        {/if}
        {#if showSnippets}
            <Snippets close={() => (showSnippets = false)} />
        {/if}
    {/if}
</main>

{#if selection && catalog.data}
    <TemplateEditor {selection} catalog={catalog.data} close={() => (selection = undefined)} />
{/if}
{#if creating}
    <EntityFormDialog
        mode="create"
        pending={createProfile.isPending}
        submit={() => createProfile.mutate(name.trim())}
        close={() => (creating = false)}
    >
        <p class="create-description">
            {t(
                'config-profiles-header-action-buttons.feature.create-a-new-config-profile-by-entering-a-name-below'
            )}<br>
            {t(
                'config-profiles-header-action-buttons.feature.you-can-customize-xray-config-after-creation'
            )}
        </p>
        <TextInput
            label={t('config-profiles-header-action-buttons.feature.profile-name')}
            bind:value={name}
            name="name"
            required
            disabled={createProfile.isPending}
            error={fieldError(createProfile.error)}
            data-autofocus
            placeholder={t('config-profiles-header-action-buttons.feature.enter-profile-name')}
        />
        <Button
            icon="TbCode"
            disabled={!catalog.data || createProfile.isPending}
            onclick={() => {
                creating = false
                selection = { kind: 'profile', name: name.trim() }
            }}
            >{t('profile-template.link')}</Button
        >
    </EntityFormDialog>
{/if}

{#if tagsOpen}
    <EntityFormDialog
        bind:this={tagsDialog}
        mode="tags"
        pending={savingTags}
        submit={() => void saveTags()}
        close={() => (tagsOpen = false)}
    >
        <TextInput
            label={t('common.field.tags')}
            name="tags"
            bind:value={tagDraft}
            data-autofocus
            placeholder="TAG1, TAG2"
            disabled={savingTags}
            error={tagsError || undefined}
        />
    </EntityFormDialog>
{/if}

{#if renameOpen}
    <EntityFormDialog
        bind:this={renameDialog}
        mode="name"
        pending={renameProfile.isPending}
        disabled={!renameName.trim()}
        submit={() => renameProfile.mutate({ uuid: renameUuid, name: renameName.trim() })}
        close={() => (renameOpen = false)}
    >
        <TextInput
            label={t('common.field.name')}
            name="name"
            bind:value={renameName}
            data-autofocus
            required
            disabled={renameProfile.isPending}
            error={renameProfile.error?.message}
        />
    </EntityFormDialog>
{/if}

<style>
    .profile-content,
    .profiles-page {
        display: flex;
        flex-direction: column;
        gap: var(--mantine-spacing-md);
    }

    .profile-list {
        align-items: start;
    }
    @media (min-width: 48em) {
        .profile-list {
            grid-template-columns: repeat(2, minmax(0, 1fr));
        }
    }

    .create-description {
        margin: 0;
        font-size: var(--mantine-font-size-sm);
    }
</style>
