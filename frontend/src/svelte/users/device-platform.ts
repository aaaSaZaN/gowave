import type { IconName } from '../ui/icons'

type PlatformKind = 'android' | 'ios' | 'macos' | 'linux' | 'windows' | 'other'

function classifyPlatform(platform: string | null | undefined): PlatformKind {
    const value = platform?.trim().toLowerCase() ?? ''
    if (!value || value === 'unknown') return 'other'
    if (value.includes('android')) return 'android'
    if (value === 'ios' || value.startsWith('ios')) return 'ios'
    if (value.includes('mac') || value.includes('darwin')) return 'macos'
    if (value.includes('linux')) return 'linux'
    if (value.includes('windows') || value.startsWith('win')) return 'windows'
    return 'other'
}

const desktopIcons: Record<PlatformKind, IconName> = {
    android: 'TbBrandAndroid',
    ios: 'TbBrandApple',
    macos: 'TbBrandFinder',
    linux: 'PiLinuxLogo',
    windows: 'TbBrandWindows',
    other: 'PiDeviceMobile'
}

const mobileIcons: Record<PlatformKind, IconName> = {
    android: 'PiAndroidLogo',
    ios: 'PiAppleLogo',
    macos: 'PiAppleLogo',
    linux: 'PiLinuxLogo',
    windows: 'PiWindowsLogo',
    other: 'PiDeviceMobile'
}

export function desktopPlatformIcon(platform: string | null | undefined): IconName {
    return desktopIcons[classifyPlatform(platform)]
}

export function mobilePlatformIcon(platform: string | null | undefined): IconName {
    return mobileIcons[classifyPlatform(platform)]
}
