<script lang="ts">
    import { locale } from '../i18n.svelte'
    import Button from './Button.svelte'

    let {
        message,
        retry,
        pending
    }: {
        message: string
        retry: () => void
        pending: boolean
    } = $props()
</script>

<div class="query-error">
    <p role="alert">{message}</p>
    <Button color="gray" variant="light" icon="TbRefresh" {pending} onclick={retry}>
        {locale.t('common.action.try-again')}
    </Button>
</div>

<style>
    .query-error {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: var(--mantine-spacing-sm);
    }

    p {
        margin: 0;
        overflow-wrap: anywhere;
    }
</style>
