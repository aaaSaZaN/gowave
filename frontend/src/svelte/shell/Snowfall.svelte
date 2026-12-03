<script lang="ts">
    import Icon from '../ui/Icon.svelte'
    import branchFlake from './snowflakes/38114.svg?raw'
    import crystalFlake from './snowflakes/1755115.svg?raw'

    let { mobile }: { mobile: boolean } = $props()

    const maxFlakeSize = 22
    const shapes = [null, branchFlake, crystalFlake]
    const remainingShapes: (string | null)[] = []
    const flakes = Array.from({ length: 44 }, (_, index) => {
        const duration = 14 + ((index * 5) % 11)
        const detailed = index % 3 === 0
        let shape: string | null = null
        if (detailed) {
            if (!remainingShapes.length) remainingShapes.push(...shapes)
            const pick = Math.floor(Math.random() * remainingShapes.length)
            shape = remainingShapes.splice(pick, 1)[0] ?? null
        }
        return {
            direction: index % 2 === 0 ? 1 : -1,
            driftScale: 0.55 + ((index * 7) % 9) * 0.1,
            detailed,
            shape,
            offset: 2 + ((index * 37) % 96),
            duration,
            // Start at different heights so flakes are already falling when enabled.
            delay: (-duration * ((index * 17) % 47)) / 47,
            size: detailed ? maxFlakeSize - 2 * (index % 4) : 2 + ((index * 3) % 4),
            opacity: 0.35 + ((index * 3) % 7) * 0.05
        }
    })
</script>

<div class="snowfall" class:mobile aria-hidden="true" style:--max-flake-size={`${maxFlakeSize}px`}>
    {#each flakes.slice(0, mobile ? 24 : flakes.length) as flake (flake)}
        <span
            class="flake"
            class:detailed={flake.detailed}
            style:--offset={`${flake.offset}%`}
            style:--direction={flake.direction}
            style:--drift-scale={flake.driftScale}
            style:--duration={`${flake.duration}s`}
            style:--delay={`${flake.delay}s`}
            style:--size={`${flake.size}px`}
            style:--opacity={flake.opacity}
        >
            {#if flake.detailed}
                <span class="shape">
                    {#if flake.shape}
                        {@html flake.shape}
                    {:else}
                        <Icon name="TbSnowflake" size={flake.size} />
                    {/if}
                </span>
            {/if}
        </span>
    {/each}
</div>

<style>
    .snowfall {
        --drift-distance: 32px;
        --entry-distance: calc(var(--max-flake-size) * 1.5);
        --fall-distance: calc(100dvh + var(--entry-distance));
        position: fixed;
        z-index: 210;
        inset: 0;
        overflow: hidden;
        pointer-events: none;
        color: light-dark(#417fa6, #deefff);
    }

    .snowfall.mobile {
        --drift-distance: 18px;
    }

    .flake {
        --drift: calc(var(--drift-distance) * var(--direction) * var(--drift-scale));
        position: absolute;
        top: calc(-1 * var(--entry-distance));
        left: var(--offset);
        width: var(--size);
        height: var(--size);
        border-radius: 50%;
        background: currentColor;
        opacity: var(--opacity);
        animation:
            fall var(--duration) linear var(--delay) infinite,
            sway calc(var(--duration) * 0.55) ease-in-out var(--delay) infinite alternate;
    }

    .flake.detailed {
        background: transparent;
    }

    .shape {
        display: block;
        width: 100%;
        height: 100%;
        animation: spin calc(var(--duration) * 0.6) linear var(--delay) infinite;
    }

    .shape :global(svg) {
        display: block;
        width: 100%;
        height: 100%;
    }

    @keyframes fall {
        from {
            translate: 0 0;
        }
        to {
            translate: 0 var(--fall-distance);
        }
    }

    @keyframes sway {
        from {
            transform: translateX(calc(-1 * var(--drift)));
        }
        to {
            transform: translateX(var(--drift));
        }
    }

    @keyframes spin {
        from {
            rotate: 0turn;
        }
        to {
            rotate: calc(var(--direction) * 1turn);
        }
    }
</style>
