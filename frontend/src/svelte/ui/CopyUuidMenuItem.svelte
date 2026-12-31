<script lang="ts">
    import { locale } from '../i18n.svelte'
    import ActionMenuItem from './ActionMenuItem.svelte'
    import { notifications } from './notification-state.svelte'

    let { uuid, iconSize = 18 }: { uuid: string; iconSize?: number } = $props()
    const t = $derived(locale.t)

    async function copy(): Promise<void> {
        try {
            await navigator.clipboard.writeText(uuid)
            notifications.show({ title: t('common.message.copied'), message: uuid, color: 'teal' })
        } catch (error) {
            notifications.show({
                title: t('common.message.error'),
                message: error instanceof Error ? error.message : String(error),
                color: 'red'
            })
        }
    }
</script>

<ActionMenuItem icon="PiCopy" {iconSize} onclick={() => void copy()}>
    {t('common.action.copy-uuid')}
</ActionMenuItem>
