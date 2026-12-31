<script lang="ts">
    import {
        CloneNodePluginCommand,
        CreateNodePluginCommand,
        DeleteNodePluginCommand,
        type GetNodePluginsCommand,
        ReorderNodePluginCommand,
        SetNodePluginTagsCommand,
        UpdateNodePluginCommand
    } from '@remnawave/backend-contract'
    import { ROUTES } from '@shared/constants/routes'
    import { NO_TAG } from '@shared/constants/tag-filter'
    import { createMutation, createQuery } from '@tanstack/svelte-query'
    import { executeCommand, submitCommand } from '../commands'
    import { locale } from '../i18n.svelte'
    import { nodesQuery } from '../nodes/queries'
    import { queryClient } from '../query-client'
    import RouteLoading from '../RouteLoading.svelte'
    import { navigate, p } from '../router'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import ActionMenuItem from '../ui/ActionMenuItem.svelte'
    import CopyUuidMenuItem from '../ui/CopyUuidMenuItem.svelte'
    import { useConfirmation } from '../ui/confirmation'
    import EmptyState from '../ui/EmptyState.svelte'
    import EntityCard from '../ui/EntityCard.svelte'
    import EntityFormDialog from '../ui/EntityFormDialog.svelte'
    import EntitySpotlight from '../ui/EntitySpotlight.svelte'
    import EntityTagBar from '../ui/EntityTagBar.svelte'
    import { applyEntityOrder, entityOrder } from '../ui/entity-order'
    import FormCard from '../ui/FormCard.svelte'
    import { fieldError } from '../ui/field-error'
    import Icon from '../ui/Icon.svelte'
    import Overlay from '../ui/Overlay.svelte'
    import PageHeader from '../ui/PageHeader.svelte'
    import QueryError from '../ui/QueryError.svelte'
    import TextInput from '../ui/TextInput.svelte'
    import { readSectionTag, writeSectionTag } from '../view-preferences'
    import PluginExecutor from './PluginExecutor.svelte'
    import { nodePluginsQuery, pluginQuery } from './queries'
    import SharedLists from './SharedLists.svelte'

    const confirmAction = useConfirmation()

    type Entry = GetNodePluginsCommand.Response['response']['nodePlugins'][number]
    type Edit = { action: 'create' } | { action: 'name' | 'tags'; uuid: string }
    const list = createQuery(() => nodePluginsQuery)
    const nodes = createQuery(() => nodesQuery)
    let shared = $state(false)
    let executor = $state(false)
    let t = $derived(locale.t)
    let tag = $state(readSectionTag('nodePlugins'))
    let activePlugin = $state<string>()
    const linkedNodes = $derived(
        nodes.data?.filter((node) => node.activePluginUuid === activePlugin) ?? []
    )
    const pluginKinds = [
        { label: 'Torrent Blocker', color: 'cyan', icon: 'TbFlame' },
        { label: 'Ingress Filter', color: 'teal', icon: 'TbLogin' },
        { label: 'Egress Filter', color: 'orange', icon: 'TbLogout' },
        { label: 'Connection Drop', color: 'grape', icon: 'TbPlugConnectedX' }
    ] as const
    let items = $derived(list.data?.nodePlugins ?? [])
    const { drag, pendingOrder } = entityOrder(
        () => items,
        async (order) => {
            if (!action.isPending && !tag) await action.mutateAsync({ kind: 'reorder', order })
        }
    )
    let visible = $derived(
        applyEntityOrder(items, $pendingOrder).filter(
            (item) => !tag || (tag === NO_TAG ? item.tags.length === 0 : item.tags.includes(tag))
        )
    )
    let editorOpen = $state(false)
    let editing = $state<Edit>({ action: 'create' })
    let value = $state('')

    const edit = createMutation(() => ({
        mutationFn: async ({ intent, value }: { intent: Edit; value: string }) => {
            if (intent.action === 'create') {
                return submitCommand(CreateNodePluginCommand, { name: value })
            }
            const { uuid } = intent
            if (intent.action === 'tags') {
                const tags = [
                    ...new Set(
                        value
                            .toUpperCase()
                            .split(/[,\s]+/)
                            .filter(Boolean)
                    )
                ]
                await submitCommand(SetNodePluginTagsCommand, { uuid, tags })
            } else {
                await submitCommand(UpdateNodePluginCommand, { uuid, name: value })
            }
            await queryClient.invalidateQueries({ queryKey: pluginQuery(uuid).queryKey })
            return undefined
        },
        onSuccess: async (created) => {
            await queryClient.invalidateQueries({ queryKey: nodePluginsQuery.queryKey })
            editorOpen = false
            if (created) {
                await navigate(ROUTES.DASHBOARD.MANAGEMENT.NODE_PLUGINS.NODE_PLUGIN_BY_UUID, {
                    params: { uuid: created.uuid }
                })
            }
        }
    }))

    const action = createMutation(() => ({
        mutationFn: async (
            change: { kind: 'clone' | 'delete'; uuid: string } | { kind: 'reorder'; order: Entry[] }
        ) => {
            switch (change.kind) {
                case 'reorder':
                    await submitCommand(ReorderNodePluginCommand, {
                        items: change.order.map(({ uuid }, viewPosition) => ({
                            uuid,
                            viewPosition
                        }))
                    })
                    return
                case 'clone':
                    await submitCommand(CloneNodePluginCommand, { cloneFromUuid: change.uuid })
                    return
                case 'delete': {
                    const command = DeleteNodePluginCommand
                    await executeCommand({ ...command, TSQ_url: command.url(change.uuid) })
                    queryClient.removeQueries({ queryKey: pluginQuery(change.uuid).queryKey })
                }
            }
        },
        onSettled: () => queryClient.invalidateQueries({ queryKey: nodePluginsQuery.queryKey })
    }))

    function open(intent: Edit, initial: string): void {
        edit.reset()
        editing = intent
        value = initial
        editorOpen = true
    }

    function changeTag(value: string): void {
        tag = value
        writeSectionTag('nodePlugins', tag)
    }
</script>

<svelte:head><title>{t('constants.node-plugins')} | Gowave</title></svelte:head>
<main class="entity-page">
    {#if list.isPending}
        <RouteLoading label={t('common.message.loading')} />
    {:else}
        <PageHeader title={`${t('constants.node-plugins')} β`} icon="TbPackage" wrapActions>
            <div class="plugin-tools">
                <div>
                    <ActionIcon
                        icon="TbBook"
                        tone="lime"
                        label={t('common.action.documentation')}
                        onclick={() =>
                            window.open(
                                'https://docs.rw/docs/learn/node-plugins',
                                '_blank',
                                'noopener,noreferrer'
                            )}
                    />
                </div>
                <div>
                    <EntitySpotlight
                        icon="TbPackage"
                        items={items.map(({ uuid, name }) => ({
                            id: uuid,
                            name,
                            href: p(ROUTES.DASHBOARD.MANAGEMENT.NODE_PLUGINS.NODE_PLUGIN_BY_UUID, {
                                params: { uuid }
                            })
                        }))}
                    />
                </div>
                <div>
                    <ActionIcon
                        icon="TbList"
                        tone="indigo"
                        label={t('common.field.shared-lists')}
                        onclick={() => (shared = true)}
                    />
                </div>
                <div>
                    <ActionIcon
                        icon="TbTerminal"
                        tone="grape"
                        label="Executor"
                        onclick={() => (executor = true)}
                    />
                </div>
                <div>
                    <ActionIcon
                        icon="TbRefresh"
                        tone="cyan"
                        label={t('common.action.refresh')}
                        pending={list.isFetching}
                        onclick={() => void list.refetch()}
                    />
                </div>
                <div>
                    <ActionIcon
                        icon="TbPlus"
                        tone="teal"
                        label={t('common.action.create')}
                        onclick={() => open({ action: 'create' }, '')}
                    />
                </div>
            </div>
        </PageHeader>
        {#if list.error}
            <QueryError
                message={list.error.message}
                pending={list.isFetching}
                retry={() => void list.refetch()}
            />
        {:else if !items.length}
            <FormCard
                icon="TbAlertTriangle"
                tone="orange"
                title={t('common.message.warning')}
                description={t(
                    'node-plugins-grid.widget.node-plugins-are-an-advanced-feature-please-review-the-documentation-before-use'
                )}
            >
                <EmptyState
                    variant="embedded"
                    icon="TbPackage"
                    label={t('node-plugins-grid.widget.no-node-plugins-yet')}
                    description={t(
                        'node-plugins-grid.widget.create-a-plugin-to-extend-node-capabilities-with'
                    )}
                >
                    {#snippet actions()}
                        <div class="kinds">
                            {#each pluginKinds as kind (kind.label)}
                                <span
                                    style:color={`var(--mantine-color-${kind.color}-light-color)`}
                                    style:background={`var(--mantine-color-${kind.color}-light)`}
                                    ><Icon name={kind.icon} size={16} />{kind.label}</span
                                >
                            {/each}
                        </div>
                    {/snippet}
                </EmptyState>
            </FormCard>
        {:else}
            <EntityTagBar {items} active={tag} select={changeTag} />
            {#if !visible.length}
                <EmptyState icon="TbPackage" label={t('common.message.nothing-found')} />
            {:else}
                <ul class="entity-grid">
                    {#each visible as config (config.uuid)}
                        {const reorderable = $derived(!action.isPending && !tag)}
                        <EntityCard
                            name={config.name}
                            icon="TbPackage"
                            active={true}
                            highlight={false}
                            tags={config.tags}
                            badges={[]}
                            label={t('common.action.actions')}
                            href={p(ROUTES.DASHBOARD.MANAGEMENT.NODE_PLUGINS.NODE_PLUGIN_BY_UUID, {
                                params: { uuid: config.uuid }
                            })}
                            reorder={reorderable ? drag(config.uuid) : undefined}
                        >
                            {#snippet actions()}
                                <ActionMenuItem
                                    icon="PiCpu"
                                    onclick={() => (activePlugin = config.uuid)}
                                    >{t('node-plugin-card.widget.active-on-nodes')}
                                </ActionMenuItem>
                                <CopyUuidMenuItem uuid={config.uuid} />
                                <ActionMenuItem
                                    icon="PiPencil"
                                    onclick={() =>
                                        open({ action: 'name', uuid: config.uuid }, config.name)}
                                    >{t('common.action.rename')}
                                </ActionMenuItem>
                                <ActionMenuItem
                                    icon="TbTags"
                                    onclick={() =>
                                        open(
                                            { action: 'tags', uuid: config.uuid },
                                            config.tags.join(', ')
                                        )}
                                    >{t('common.field.tags')}
                                </ActionMenuItem>
                                <ActionMenuItem
                                    icon="TbCopy"
                                    disabled={action.isPending}
                                    onclick={() =>
                                        action.mutate({ kind: 'clone', uuid: config.uuid })}
                                    >{t('common.action.clone')}
                                </ActionMenuItem>
                                <ActionMenuItem
                                    icon="PiTrashDuotone"
                                    data-tone="red"
                                    disabled={action.isPending}
                                    onclick={async () => {
                                        if (
                                            await confirmAction(
                                                t('common.message.confirm-action-description')
                                            )
                                        )
                                            action.mutate({ kind: 'delete', uuid: config.uuid })
                                    }}
                                    >{t('common.action.delete')}
                                </ActionMenuItem>
                            {/snippet}
                        </EntityCard>
                    {/each}
                </ul>
            {/if}
        {/if}
        {#if activePlugin}
            <Overlay
                width={620}
                icon="TbPackage"
                tone="teal"
                title={t('node-plugin-card.widget.active-on-nodes')}
                close={() => (activePlugin = undefined)}
            >
                {#if nodes.isPending}
                    <RouteLoading compact />
                {:else if nodes.isError}
                    <QueryError
                        message={nodes.error.message}
                        pending={nodes.isFetching}
                        retry={() => void nodes.refetch()}
                    />
                {:else if !linkedNodes.length}
                    <EmptyState
                        variant="embedded"
                        icon="TbServerCog"
                        label={t('common.message.nothing-found')}
                    />
                {:else}
                    <ul>
                        {#each linkedNodes as node (node.uuid)}
                            <li>
                                <a
                                    href={p('/dashboard/open/node/:id', {
                                        params: { id: node.uuid }
                                    })}
                                    >{node.name}</a
                                >
                            </li>
                        {/each}
                    </ul>
                {/if}
            </Overlay>
        {/if}
        {#if action.error}
            <p role="alert">{action.error.message}</p>
        {/if}

        {#if shared}
            <SharedLists close={() => (shared = false)} />
        {/if}
        {#if executor}
            <PluginExecutor nodes={nodes.data ?? []} close={() => (executor = false)} />
        {/if}
    {/if}
    {#if editorOpen}
        <EntityFormDialog
            mode={editing.action}
            pending={edit.isPending}
            submit={() => edit.mutate({ intent: editing, value: value.trim() })}
            close={() => (editorOpen = false)}
        >
            <TextInput
                label={editing.action === 'tags' ? t('common.field.tags') : t('common.field.name')}
                name={editing.action === 'tags' ? 'tags' : 'name'}
                required={editing.action !== 'tags'}
                data-autofocus
                disabled={edit.isPending}
                placeholder={editing.action === 'create' ? 'My Node Plugin' : undefined}
                bind:value
                error={fieldError(edit.error)}
            />
        </EntityFormDialog>
    {/if}
</main>
<style>
    .plugin-tools {
        display: flex;
        flex-wrap: wrap;
        gap: var(--mantine-spacing-xs);
    }
    .plugin-tools > div {
        flex: 0 0 auto;
    }
    .kinds {
        display: flex;
        flex-wrap: wrap;
        justify-content: center;
        gap: var(--mantine-spacing-sm);
    }
    .kinds span {
        display: flex;
        align-items: center;
        gap: 5px;
        height: 26px;
        padding-inline: 13px;
        border-radius: var(--mantine-radius-md);
        font-size: 13px;
        font-weight: 700;
        letter-spacing: 0.25px;
        text-transform: uppercase;
    }
</style>
