import assert from 'node:assert/strict'
import { test } from 'node:test'
import { desktopPlatformIcon, mobilePlatformIcon } from './device-platform'

void test('desktopPlatformIcon maps platform names to React-parity icons', () => {
    assert.equal(desktopPlatformIcon('Android'), 'TbBrandAndroid')
    assert.equal(desktopPlatformIcon('iOS'), 'TbBrandApple')
    assert.equal(desktopPlatformIcon('macOS'), 'TbBrandFinder')
    assert.equal(desktopPlatformIcon('macOS 15'), 'TbBrandFinder')
    assert.equal(desktopPlatformIcon('Linux'), 'PiLinuxLogo')
    assert.equal(desktopPlatformIcon('Windows'), 'TbBrandWindows')
    assert.equal(desktopPlatformIcon('Windows 11'), 'TbBrandWindows')
    assert.equal(desktopPlatformIcon('Unknown'), 'PiDeviceMobile')
    assert.equal(desktopPlatformIcon(null), 'PiDeviceMobile')
    assert.equal(desktopPlatformIcon(undefined), 'PiDeviceMobile')
    assert.equal(desktopPlatformIcon(''), 'PiDeviceMobile')
})

void test('mobilePlatformIcon maps platform names to React-parity Phosphor icons', () => {
    assert.equal(mobilePlatformIcon('Android'), 'PiAndroidLogo')
    assert.equal(mobilePlatformIcon('iOS'), 'PiAppleLogo')
    assert.equal(mobilePlatformIcon('macOS'), 'PiAppleLogo')
    assert.equal(mobilePlatformIcon('macOS 15'), 'PiAppleLogo')
    assert.equal(mobilePlatformIcon('Linux'), 'PiLinuxLogo')
    assert.equal(mobilePlatformIcon('Windows'), 'PiWindowsLogo')
    assert.equal(mobilePlatformIcon('Windows 11'), 'PiWindowsLogo')
    assert.equal(mobilePlatformIcon('Unknown'), 'PiDeviceMobile')
    assert.equal(mobilePlatformIcon(null), 'PiDeviceMobile')
    assert.equal(mobilePlatformIcon(undefined), 'PiDeviceMobile')
    assert.equal(mobilePlatformIcon(''), 'PiDeviceMobile')
})
