<script lang="ts">
    import { buildOpenEntityUrl, OPEN_ENTITY, ROUTES } from '@shared/constants/routes'
    import { locale } from '../i18n.svelte'
    import { navigate } from '../router'
    import ActionIcon from '../ui/ActionIcon.svelte'
    import { notifications } from '../ui/notification-state.svelte'
    import PageHeader from '../ui/PageHeader.svelte'
    import TextInput from '../ui/TextInput.svelte'
    import ThemeIcon from '../ui/ThemeIcon.svelte'
    import { type QuickTarget, targets, validEntityId } from './quick-open'

    let t = $derived(locale.t)
    const icons = {
        user: 'PiUsers',
        host: 'PiListChecks',
        node: 'HiServer',
        'config-profile': 'XrayLogo',
        'internal-squad': 'TbCirclesRelation',
        'external-squad': 'TbWebhook',
        'node-plugin': 'TbPackage',
        'subpage-config': 'PiArrowsInCardinalFill'
    } as const
    let values = $state<Partial<Record<QuickTarget, string>>>({})
    let failure = $state('')

    function copy(entity: QuickTarget, id: string): void {
        failure = ''
        const url = buildOpenEntityUrl(entity, id)
        void navigator.clipboard.writeText(url).then(
            () =>
                notifications.show({
                    title: t('common.message.copied'),
                    message: url,
                    color: 'teal'
                }),
            (error: unknown) => (failure = error instanceof Error ? error.message : String(error))
        )
    }
</script>

<svelte:head><title>{t('constants.quick-open')} | Gowave</title></svelte:head>
<main>
    <PageHeader
        title={t('constants.quick-open')}
        description={t('quick-open.page.description')}
        icon="TbLink"
        iconSize={20}
    />
    <div class="targets">
        {#each targets as [entity, label] (entity)}
            {const id = $derived(values[entity]?.trim() ?? '')}
            {const valid = $derived(validEntityId(entity, id))}
            <form
                onsubmit={(event) => {
                    event.preventDefault()
                    if (valid)
                        void navigate(ROUTES.DASHBOARD.OPEN_ENTITY, { params: { entity, id } })
                }}
                aria-label={t(label)}
            >
                <div class="target-heading">
                    <ThemeIcon icon={icons[entity]} />
                    <div>
                        <h2>{t(label)}</h2>
                        <code>{`/dashboard/open/${entity}/:id`}</code>
                    </div>
                </div>
                <div class="target-form">
                    <TextInput
                        name={entity}
                        aria-label={entity === OPEN_ENTITY.USER ? 'User ID' : 'UUID'}
                        bind:value={() => values[entity] ?? '', (value) => (values[entity] = value)}
                        spellcheck="false"
                        autocomplete="off"
                        inputmode={entity === OPEN_ENTITY.USER ? 'numeric' : 'text'}
                        placeholder={entity === OPEN_ENTITY.USER
                            ? '77'
                            : '00000000-0000-0000-0000-000000000000'}
                        aria-invalid={!!id && !valid}
                    />
                    <ActionIcon
                        icon="TbLink"
                        label={t('common.action.copy-link')}
                        size={36}
                        iconSize={18}
                        disabled={!valid}
                        onclick={() => copy(entity, id)}
                    />
                    <ActionIcon
                        icon="TbArrowRight"
                        label={t('common.action.open')}
                        type="submit"
                        tone="teal"
                        size={36}
                        iconSize={18}
                        disabled={!valid}
                    />
                </div>
            </form>
        {/each}
    </div>
    {#if failure}
        <p role="alert">{failure}</p>
    {/if}
</main>

<style>
    main,
    .targets,
    form {
        display: grid;
        min-width: 0;
        gap: var(--mantine-spacing-md);
    }
    form {
        gap: var(--mantine-spacing-sm);
        padding: var(--mantine-spacing-md);
        border: 1px solid var(--gw-panel-border);
        border-radius: var(--mantine-radius-md);
        background: var(--gw-raised-bg);
    }
    .target-heading {
        display: flex;
        align-items: center;
        min-width: 0;
        gap: var(--mantine-spacing-sm);
    }
    .target-form {
        display: grid;
        grid-template-columns: minmax(0, 1fr) auto auto;
        align-items: center;
        min-width: 0;
        gap: var(--mantine-spacing-xs);
    }
    h2 {
        margin: 0;
        font-size: var(--mantine-font-size-sm);
        font-weight: 600;
        line-height: var(--mantine-line-height-sm);
    }
    .target-heading > div {
        display: grid;
        min-width: 0;
        gap: 2px;
    }
    code {
        padding: 2px 6px;
        overflow: hidden;
        font: 0.7rem / var(--mantine-line-height) var(--mantine-font-family-monospace);
        text-overflow: ellipsis;
        white-space: nowrap;
    }
    @media (min-width: 48em) {
        .targets {
            grid-template-columns: repeat(2, minmax(0, 1fr));
        }
    }
</style>
