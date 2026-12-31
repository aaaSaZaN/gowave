<script lang="ts">
    import {
        CreateSubscriptionTemplateCommand,
        DeleteSubscriptionTemplateCommand,
        ReorderSubscriptionTemplateCommand,
        SetSubscriptionTemplateTagsCommand,
        UpdateSubscriptionTemplateCommand
    } from '@remnawave/backend-contract'
    import { NO_TAG } from '@shared/constants/tag-filter'
    import { createMutation, createQuery } from '@tanstack/svelte-query'
    import { executeCommand, submitCommand } from '../commands'
    import { locale } from '../i18n.svelte'
    import { queryClient } from '../query-client'
    import RouteLoading from '../RouteLoading.svelte'
    import { navigate, p, route } from '../router'
    import { subscriptionTemplatesQuery, templateQuery } from '../subscriptions/queries'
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
    import { fieldError } from '../ui/field-error'
    import PageHeader from '../ui/PageHeader.svelte'
    import QueryError from '../ui/QueryError.svelte'
    import TextInput from '../ui/TextInput.svelte'
    import { readSectionTag, writeSectionTag } from '../view-preferences'
    import {
        type Template,
        type TemplateType,
        templateLogos,
        templateType,
        templateTypes
    } from './templates'

    const confirmAction = useConfirmation()

    const list = createQuery(() => subscriptionTemplatesQuery)
    let t = $derived(locale.t)
    let type = $derived(templateType(route.params['type']) ?? 'MIHOMO')
    let templates = $derived(
        list.data?.templates.filter((item) => item.templateType === type) ?? []
    )
    let selectedTags = $state<Partial<Record<TemplateType, string>>>({})
    let activeTag = $derived(selectedTags[type] ?? readSectionTag(`templates:${type}`))
    const { drag, pendingOrder } = entityOrder(
        () => templates,
        async (order) => {
            if (!mutate.isPending && !activeTag) await mutate.mutateAsync(order)
        }
    )
    let visible = $derived(
        applyEntityOrder(templates, $pendingOrder).filter(
            (template) =>
                !activeTag ||
                (activeTag === NO_TAG
                    ? template.tags.length === 0
                    : template.tags.includes(activeTag))
        )
    )
    let dialogOpen = $state(false)
    let editing = $state<Template | null>(null)
    let editingTags = $state(false)
    let value = $state('')

    const edit = createMutation(() => ({
        mutationFn: async (input: {
            template: Template | null
            tags: boolean
            type: TemplateType
            value: string
        }) => {
            if (!input.template) {
                return submitCommand(CreateSubscriptionTemplateCommand, {
                    name: input.value,
                    templateType: input.type
                })
            }
            const { uuid } = input.template
            if (input.tags) {
                const tags = [
                    ...new Set(
                        input.value
                            .toUpperCase()
                            .split(/[,\s]+/)
                            .filter(Boolean)
                    )
                ]
                await submitCommand(SetSubscriptionTemplateTagsCommand, { uuid, tags })
            } else {
                await submitCommand(UpdateSubscriptionTemplateCommand, { uuid, name: input.value })
            }
            await queryClient.invalidateQueries({ queryKey: templateQuery(uuid).queryKey })
            return undefined
        },
        onSuccess: async (created) => {
            dialogOpen = false
            if (created) {
                await navigate('/dashboard/templates/:type/:uuid', {
                    params: { type: created.templateType, uuid: created.uuid }
                })
            }
            await queryClient.invalidateQueries({ queryKey: subscriptionTemplatesQuery.queryKey })
        }
    }))

    const mutate = createMutation(() => ({
        mutationFn: async (input: string | Template[]) => {
            if (typeof input === 'string') {
                const command = DeleteSubscriptionTemplateCommand
                await executeCommand({ ...command, TSQ_url: command.url(input) })
                queryClient.removeQueries({ queryKey: templateQuery(input).queryKey })
            } else {
                await submitCommand(ReorderSubscriptionTemplateCommand, {
                    items: input.map(({ uuid }, viewPosition) => ({ uuid, viewPosition }))
                })
            }
        },
        onSettled: () =>
            queryClient.invalidateQueries({ queryKey: subscriptionTemplatesQuery.queryKey })
    }))

    function open(template: Template | null, tags: boolean): void {
        edit.reset()
        editing = template
        editingTags = tags
        value = template ? (tags ? template.tags.join(', ') : template.name) : ''
        dialogOpen = true
    }

    function selectTag(tag: string): void {
        selectedTags[type] = tag
        writeSectionTag(`templates:${type}`, tag)
    }
</script>

<svelte:head>
    {#if route.params['type']}
        <title>{templateTypes[type].title} | Gowave</title>
    {/if}
</svelte:head>
{#if route.params['type']}
    <main class="entity-page">
        {#if list.isPending}
            <RouteLoading label={t('common.message.loading')} />
        {:else}
            <PageHeader title={templateTypes[type].title} icon={templateLogos[type]}>
                <EntitySpotlight
                    icon={templateLogos[type]}
                    items={templates.map(({ uuid, name }) => ({
                        id: uuid,
                        name,
                        href: p('/dashboard/templates/:type/:uuid', { params: { type, uuid } })
                    }))}
                />
                <ActionIcon
                    icon="TbRefresh"
                    tone="cyan"
                    label={t('common.action.refresh')}
                    pending={list.isFetching}
                    onclick={() => void list.refetch()}
                />
                <ActionIcon
                    icon="TbPlus"
                    tone="teal"
                    label={t('common.action.create')}
                    onclick={() => open(null, false)}
                />
            </PageHeader>
            {#if list.isError}
                <QueryError
                    message={list.error.message}
                    pending={list.isFetching}
                    retry={() => void list.refetch()}
                />
            {:else}
                <EntityTagBar items={templates} active={activeTag} select={selectTag} />
                {#if !visible.length}
                    <EmptyState
                        icon={templateLogos[type]}
                        label={t('common.message.nothing-found')}
                    />
                {:else}
                    <ul class="entity-grid">
                        {#each visible as template (template.uuid)}
                            {const active = $derived(template.name === 'Default')}
                            {const reorderable = $derived(!mutate.isPending && !activeTag)}
                            <EntityCard
                                name={template.name}
                                icon={templateLogos[type]}
                                {active}
                                tags={template.tags}
                                badges={[]}
                                label={t('common.action.actions')}
                                href={p('/dashboard/templates/:type/:uuid', {
                                    params: { type, uuid: template.uuid }
                                })}
                                reorder={reorderable ? drag(template.uuid) : undefined}
                            >
                                {#snippet actions()}
                                    <CopyUuidMenuItem uuid={template.uuid} />
                                    <ActionMenuItem
                                        icon="PiPencil"
                                        disabled={active}
                                        onclick={() => open(template, false)}
                                        >{t('common.action.rename')}
                                    </ActionMenuItem>
                                    <ActionMenuItem
                                        icon="TbTags"
                                        onclick={() => open(template, true)}
                                        >{t('common.field.tags')}
                                    </ActionMenuItem>
                                    <ActionMenuItem
                                        icon="PiTrashDuotone"
                                        data-tone="red"
                                        disabled={mutate.isPending || active}
                                        onclick={async () => {
                                            if (
                                                await confirmAction(
                                                    t('common.message.confirm-action-description')
                                                )
                                            )
                                                mutate.mutate(template.uuid)
                                        }}
                                        >{t('common.action.delete')}
                                    </ActionMenuItem>
                                {/snippet}
                            </EntityCard>
                        {/each}
                    </ul>
                {/if}
            {/if}
            {#if mutate.error}
                <p role="alert">{mutate.error.message}</p>
            {/if}
        {/if}
        {#if dialogOpen}
            <EntityFormDialog
                mode={editing ? (editingTags ? 'tags' : 'name') : 'create'}
                pending={edit.isPending}
                submit={() =>
                    edit.mutate({
                        template: editing,
                        tags: editingTags,
                        type,
                        value: value.trim()
                    })}
                close={() => (dialogOpen = false)}
            >
                <TextInput
                    label={editingTags
                        ? t('common.field.tags')
                        : editing
                          ? t('common.field.name')
                          : t('header-action-buttons.feature.template-name')}
                    name={editingTags ? 'tags' : 'name'}
                    required={!editingTags}
                    data-autofocus
                    disabled={edit.isPending}
                    placeholder={!editing ? 'My Mihomo template' : undefined}
                    bind:value
                    error={fieldError(edit.error)}
                />
            </EntityFormDialog>
        {/if}
    </main>
{/if}
