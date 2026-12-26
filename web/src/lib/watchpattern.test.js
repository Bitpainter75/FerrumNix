import { describe, expect, it } from 'vitest'
import { patternFromName } from './watch.js'

describe('patternFromName mit Nummer des Baus', () => {
  it.each([
    ['FerrumPix-1.0.6-1-amd64.deb', 'latest', 'FerrumPix-*-amd64.deb'],
    ['FerrumPix-1.0.6-1-x86_64.AppImage', 'latest', 'FerrumPix-*-x86_64.AppImage'],
    ['app-qt6_1.2.13-0_amd64.deb', 'v1.2.13', 'app-qt6_*-0_amd64.deb'],
    ['app-1.4.0-64.zip', 'latest', 'app-*-64.zip'],
    ['app-1.4.0-32bit.zip', 'latest', 'app-*-32bit.zip'],
  ])('%s', (name, tag, want) => expect(patternFromName(name, tag)).toBe(want))
})
