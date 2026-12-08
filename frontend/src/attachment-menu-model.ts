export type MenuPlugin = { id: string; name: string; description: string; source: 'bot' | 'codex' };
export function pluginReferenceId(source: MenuPlugin['source'], id: string): string {
  return `${source}-plugin:${id}`;
}

export type BotPluginItem = {
  id: string;
  title: string;
  titleZh?: string;
  description: string;
  installed: boolean;
  enabled: boolean;
  status: string;
};
export type BotPluginCatalog = { items: BotPluginItem[]; syncState?: string };
export type NativePluginItem = { id: string; name: string; description: string; source: string };

// A configured package is available to the resident Bot independently of
// whether it contributes a Skill, an MCP server, or both.
export function botMenuPlugins(items: BotPluginItem[], locale = 'en-US'): MenuPlugin[] {
  return items
    .filter(item => item.installed && item.enabled && ['enabled', 'ready', 'update_available'].includes(item.status))
    .map(item => ({
      id: pluginReferenceId('bot', item.id),
      name: (locale === 'zh-CN' && item.titleZh) || item.title,
      description: item.description,
      source: 'bot',
    }));
}

export function nativeMenuPlugins(items: NativePluginItem[]): MenuPlugin[] {
  const seen = new Set<string>();
  return items
    .filter(item => item.source === 'codex' && !!item.id && !!item.name && (!seen.has(item.id) && seen.add(item.id)))
    .map(item => ({
      id: pluginReferenceId('codex', item.id),
      name: item.name,
      description: item.description,
      source: 'codex',
    }));
}

// Present both plugin sources as one deterministic merged list so return order
// never shifts rows or flashes one source ahead of the other.
export function mergeMenuPlugins(bot: readonly MenuPlugin[], native: readonly MenuPlugin[]): MenuPlugin[] {
  const seen = new Set<string>();
  const merged: MenuPlugin[] = [];
  for (const plugin of [...bot, ...native]) {
    if (!plugin.id || seen.has(plugin.id)) continue;
    seen.add(plugin.id);
    merged.push(plugin);
  }
  return merged;
}

export function sameMenuPlugins(a: readonly MenuPlugin[], b: readonly MenuPlugin[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (
      a[i].id !== b[i].id ||
      a[i].name !== b[i].name ||
      a[i].description !== b[i].description ||
      a[i].source !== b[i].source
    ) {
      return false;
    }
  }
  return true;
}

export function attachmentMenuDescription(description: string) {
  const text = description.replace(/\s+/g, ' ').trim();
  const first = text.match(/^.*?[.!?。！？](?=\s|$)/)?.[0] ?? text;
  const characters = Array.from(first);
  return characters.length > 72 ? characters.slice(0, 71).join('').trimEnd() + '…' : first;
}

export type MenuPluginSources = {
  loadBot: () => Promise<BotPluginCatalog>;
  loadNative: () => Promise<NativePluginItem[]>;
};

export function createMenuPluginStore() {
  const cache = new Map<string, MenuPlugin[]>();
  let activeGeneration = 0;

  return {
    cached(locale: string): MenuPlugin[] | null {
      return cache.get(locale) ?? null;
    },
    clear() {
      cache.clear();
      activeGeneration++;
    },
    async load(locale: string, sources: MenuPluginSources): Promise<{ plugins: MenuPlugin[]; stale: boolean }> {
      const generation = ++activeGeneration;
      const [botResult, nativeResult] = await Promise.allSettled([
        Promise.resolve().then(() => sources.loadBot()),
        Promise.resolve().then(() => sources.loadNative()),
      ]);
      const bot =
        botResult.status === 'fulfilled' && botResult.value && botResult.value.syncState !== 'pending'
          ? botMenuPlugins(botResult.value.items ?? [], locale)
          : [];
      const native =
        nativeResult.status === 'fulfilled' && Array.isArray(nativeResult.value)
          ? nativeMenuPlugins(nativeResult.value)
          : [];
      const plugins = mergeMenuPlugins(bot, native);
      const stale = generation !== activeGeneration;
      if (!stale) {
        cache.set(locale, plugins);
      }
      return { plugins, stale };
    },
  };
}

export const sharedAttachmentMenuStore = createMenuPluginStore();
