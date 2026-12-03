import {distributionNames} from './linux-release.mjs';
import {validateTag} from './release-version.mjs';
import {windowsRelease} from './windows-version.mjs';

export const windowsUpdateAssets = ['windows-update.json', 'windows-update.json.sig'];

export function platformAssets(platform, tag, {windowsUpdates = false} = {}) {
  switch (platform) {
    case 'linux': {
      const version = validateTag(tag);
      return [...new Set(['amd64', 'arm64'].flatMap(arch => distributionNames(version, arch)))];
    }
    case 'windows': {
      const {version, channel} = windowsRelease(tag);
      const base = `Caelis-Bot-${version}-windows-amd64-${channel}`;
      const packages = ['-Setup.exe', '.zip'].flatMap(ext => ['', '.sha256', '.build.json'].map(sidecar => base + ext + sidecar));
      return windowsUpdates ? [...packages, ...windowsUpdateAssets] : packages;
    }
    case 'macos': {
      const base = `Caelis-Bot-${validateTag(tag)}-macos-arm64`;
      return [base + '.dmg', base + '.dmg.sha256', 'appcast.xml', 'latest.json', 'latest.json.sig',
        base + '-stable.publication.json'];
    }
    default: throw new Error(`Unknown release platform: ${platform}`);
  }
}
