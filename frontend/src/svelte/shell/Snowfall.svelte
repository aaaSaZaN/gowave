<script lang="ts">
    import Icon from '../ui/Icon.svelte'

    let { mobile }: { mobile: boolean } = $props()

    const flakes = Array.from({ length: 44 }, (_, index) => {
        const duration = 14 + ((index * 5) % 11)
        return {
            driftDirection: index % 2 === 0 ? 1 : -1,
            detailed: index % 5 === 0,
            offset: 2 + ((index * 37) % 96),
            duration,
            // Start at different heights so flakes are already falling when enabled.
            delay: (-duration * ((index * 17) % 47)) / 47,
            size: 2 + ((index * 3) % 4),
            opacity: 0.35 + ((index * 3) % 7) * 0.05
        }
    })
</script>

<div class="snowfall" class:mobile aria-hidden="true">
    {#each flakes.slice(0, mobile ? 24 : flakes.length) as flake (flake)}
        <span
            class="flake"
            class:detailed={flake.detailed}
            style:--offset={`${flake.offset}%`}
            style:--drift-direction={flake.driftDirection}
            style:--duration={`${flake.duration}s`}
            style:--delay={`${flake.delay}s`}
            style:--size={`${flake.size}px`}
            style:--opacity={flake.opacity}
        >
            {#if flake.detailed}
                <Icon name="TbSnowflake" size={8} />
            {/if}
        </span>
    {/each}
</div>

<style>
    .snowfall {
        --drift-distance: 16px;
        --fall-distance: calc(100dvh + 8px);
        position: fixed;
        z-index: 210;
        inset: 0;
        overflow: hidden;
        pointer-events: none;
        color: light-dark(#417fa6, #deefff);
    }

    .snowfall.mobile {
        --drift-distance: 9px;
    }

    .flake {
        --drift: calc(var(--drift-distance) * var(--drift-direction));
        position: absolute;
        top: -8px;
        left: var(--offset);
        width: var(--size);
        height: var(--size);
        border-radius: 50%;
        background: currentColor;
        opacity: var(--opacity);
        animation: fall var(--duration) linear var(--delay) infinite;
    }

    .flake.detailed {
        display: flex;
        width: 8px;
        height: 8px;
        background: transparent;
    }

    @keyframes fall {
        0% {
            transform: translate(0, 0);
        }
        25% {
            transform: translate(var(--drift), calc(var(--fall-distance) / 4));
        }
        75% {
            transform: translate(calc(-1 * var(--drift)), calc(var(--fall-distance) * 0.75));
        }
        100% {
            transform: translate(0, var(--fall-distance));
        }
    }
</style>
