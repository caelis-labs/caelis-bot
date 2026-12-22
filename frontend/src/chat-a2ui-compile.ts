import {questionIssue, type Question} from './chat-a2ui-study.ts';
import {ExpressParser} from '@a2ui/agent';
import {DataContext, getComponentReferences, MessageProcessor, STRICT_VALIDATION, type SurfaceModel} from '@a2ui/web_core';
import {MAX_GLOBAL_DEPTH, validateRecursionAndPaths} from '@a2ui/web_core/validation';
import type {CreateSurfaceMessage} from '@a2ui/web_core/v1_0';
import {chatEvent, openUrlAction} from './chat-a2ui-actions.ts';
import {chatCatalog, formComponents, maxChatInstances, type FlowChart} from './chat-a2ui-catalog.ts';
import {deferredChartValue, maxChartCategories, normalizeCartesianChart, normalizePieChart} from './chat-a2ui-chart-data.ts';

const chatSurfaceId = 'chat';
const parser = new ExpressParser(chatCatalog, chatSurfaceId, 'v1.0');
export const maxChatSourceBytes = 256 * 1024;
const maxItems = 12;
const maxExpressionDepth = 5;
export const chatValidation = {...STRICT_VALIDATION, targetVersion: 'v1.0'} as const;
const forbidden = new Set([...Object.getOwnPropertyNames(Object.prototype), 'prototype', 'surface', 'deleteSurface']);

export type ChatA2uiDiagnostic = {
 code: string; reason: string; component?: string; componentType?: string;
 property?: string; line?: number; column?: number; limit?: number;
};
type Result = {message: CreateSurfaceMessage; diagnostic?: never} | {message?: never; diagnostic: ChatA2uiDiagnostic};
type ChatComponent = NonNullable<CreateSurfaceMessage['createSurface']['components']>[number];

function sourceIssue(body: string): ChatA2uiDiagnostic | undefined {
 if (new TextEncoder().encode(body).length > maxChatSourceBytes) {
  return {code: 'source-size', reason: 'Express source is too large.', limit: maxChatSourceBytes};
 }
 // Screen keys before Express materializes data. This also guards the parser's
 // own stack, independently of the SDK's wire and function recursion checks.
 let unsafeKey: string | undefined;
 let invalidString = false;
 const shape = body.replace(/"(?:\\[^\r\n]|[^"\\\r\n])*"([ \t\r\n]*:)?/g, (token, key: string | undefined) => {
  try {
   const literal = JSON.parse(key ? token.slice(0, -key.length) : token);
   if (key && forbidden.has(literal)) unsafeKey = literal;
  } catch { invalidString = true; }
  return token.replace(/[^\r\n]/g, ' ');
 });
 if (invalidString || !/^[\w\s=,()[\]{}:/$.?@-]*$/u.test(shape)) return {code: 'source-syntax', reason: 'Use Express syntax and double-quoted strings.'};
 unsafeKey ??= (shape.match(/[a-z_]\w*/gi) ?? []).find(word => forbidden.has(word));
 if (unsafeKey) return {code: 'source-key', property: unsafeKey, reason: 'This key or directive is reserved.'};
 for (const path of shape.match(/\$\/?[\w./~-]+/g) ?? []) {
  if (path.split('/').length > MAX_GLOBAL_DEPTH) {
   return {code: 'source-path', property: path, reason: 'Data path has too many segments.', limit: MAX_GLOBAL_DEPTH};
  }
  if (path.split('/').some(segment => /^\d+$/.test(segment) && Number(segment) >= maxItems)) {
   return {code: 'source-list', property: path, reason: 'Data index exceeds the supported list size.', limit: maxItems};
  }
 }
 let depth = 0;
 for (const char of shape) {
  if ('([{'.includes(char) && ++depth > 64) return {code: 'source-nesting', reason: 'Express delimiter nesting exceeds the parser budget.', limit: 64};
  if (')]}'.includes(char) && depth > 0) depth--;
 }
}

// Only literal labels and points get the larger budget. Bindings, templates,
// function arguments and the series list retain the ordinary collection cap.
function chartPoints(component: ChatComponent) {
 if (component.component !== 'LineChart' && component.component !== 'BarChart') return;
 const series: {values?: unknown}[] = Array.isArray(component.series) ? component.series : [];
 return new Set([component.categories, component.values, ...series.map(item => item?.values)]);
}

function dataIssue(value: unknown, property: string, points?: Set<unknown>): ChatA2uiDiagnostic | undefined {
 if (!value || typeof value !== 'object') return;
 const pointList = Array.isArray(value) && points?.has(value) && value.every(v => typeof v === 'string' || typeof v === 'number');
 const limit = pointList ? maxChartCategories : Array.isArray(value) ? maxItems : 40;
 const entries = Object.entries(value);
 if (entries.length > limit) return {code: 'data-width', property, reason: 'This list or object has too many entries.', limit};
 for (const [key, item] of entries) {
  const path = `${property}.${key}`;
  if (forbidden.has(key)) return {code: 'source-key', property: path, reason: 'This key is reserved.'};
  const issue = dataIssue(item, path, points);
  if (issue) return issue;
 }
}

function expressionLimitExceeded(value: unknown, depth = 0): boolean {
 if (!value || typeof value !== 'object') return false;
 const record = value as Record<string, unknown>;
 const argumentKey = Object.hasOwn(record, 'functionCall') && record.functionCall && typeof record.functionCall === 'object'
  ? 'functionCall'
  : (Object.hasOwn(record, '@call') || Object.hasOwn(record, 'call')) && Object.hasOwn(record, 'args') ? 'args' : undefined;
 if (argumentKey !== undefined && depth >= maxExpressionDepth) return true;
 return Object.entries(record).some(([key, child]) => expressionLimitExceeded(child, key === argumentKey ? depth + 1 : depth));
}

function hasOpenUrl(value: unknown): boolean {
 if (!value || typeof value !== 'object') return false;
 const record = value as Record<string, unknown>;
 return (record['@call'] ?? record.call) === 'openUrl' || Object.values(record).some(hasOpenUrl);
}

function valueIssue(value: unknown, property: string): ChatA2uiDiagnostic | undefined {
 let diagnostic: ChatA2uiDiagnostic | undefined;
 try { validateRecursionAndPaths(value); }
 catch (error) {
  diagnostic = {code: 'sdk-value', property, reason: error instanceof Error ? error.message : 'Invalid A2UI value.'};
 }
 // The SDK bounds wire depth. Chat retains its separate expression budget.
 if (!diagnostic && expressionLimitExceeded(value)) {
  diagnostic = {code: 'expression-depth', property, limit: maxExpressionDepth,
   reason: `Use at most ${maxExpressionDepth} nested function calls. Simplify this expression or derive intermediate values.`};
 }
 if (diagnostic && value && typeof value === 'object') {
  for (const [key, child] of Object.entries(value)) {
   const issue = valueIssue(child, `${property}.${key}`);
   if (issue) return issue;
  }
 }
 return diagnostic;
}

function location(body: string, id?: string, type?: string, key?: string) {
 if (!id && !type) return {};
 const matches = [...body.matchAll(/^\s*([\w-]+)\s*=\s*([\w-]+)\s*\(/gm)]
  .filter(match => id ? match[1] === id : match[2] === type);
 const withKey = key === undefined ? matches : matches.filter(match => {
  const end = body.indexOf('\n', match.index + match[0].length);
  return new RegExp(`\\b${key.replace(/[^\w-]/g, '\\$&')}\\s*=`).test(body.slice(match.index, end === -1 ? undefined : end));
 });
 const match = (withKey.length === 1 ? withKey : matches.length === 1 ? matches : [])[0];
 if (!match) return {};
 const offset = match.index + match[0].indexOf(match[1]);
 const indent = offset - body.lastIndexOf('\n', offset - 1) - 1;
 return {component: match[1], line: body.slice(0, offset).split('\n').length, column: indent + 1};
}

function compilationIssue(body: string, error: unknown): ChatA2uiDiagnostic {
 const failure = error as {message?: string; line?: number; column?: number;
  cause?: {compName?: string; propName?: string; childId?: string}};
 const {compName, propName, childId} = failure.cause ?? {};
 return {code: 'express', reason: failure.message ?? 'Express compilation failed.', componentType: compName, property: propName,
  ...location(body, childId, compName, propName),
  ...(failure.line === undefined ? {} : {line: failure.line, column: (failure.column ?? 0) + 1})};
}

function componentIssue(body: string, component: ChatComponent, issue: ChatA2uiDiagnostic) {
 // Inline components get IDs based on their owning assignment.
 const id = component.id;
 const at = [id, ...[...id.matchAll(/_/g)].reverse().map(match => id.slice(0, match.index))]
  .map(candidate => location(body, candidate)).find(candidate => candidate.line !== undefined);
 return {...issue, ...at, component: id, componentType: component.component};
}

function gridIssue(body: string, components: ChatComponent[]) {
 const cells = new Map(components.filter(component => component.component === 'Cell').map(component => [component.id, component]));
 for (const grid of components.filter(component => component.component === 'Grid')) {
  for (const [child] of getComponentReferences(grid, chatCatalog.componentRefMap)) {
   const cell = cells.get(child);
   if (cell && Number(cell.span) > Number(grid.columns)) {
    return componentIssue(body, cell, {code: 'grid-span', property: 'span',
     reason: `Cell span exceeds the ${grid.columns} columns of Grid '${grid.id}'.`, limit: Number(grid.columns)});
   }
  }
 }
}

function needsRow(value: unknown): boolean {
 if (!value || typeof value !== 'object') return false;
 const record = value as Record<string, unknown>;
 if (typeof record['@path'] === 'string') return !record['@path'].startsWith('/');
 return record['@call'] === '@index' || Object.values(record).some(needsRow);
}

// Keep object fields and array lengths visible to validation. Only a binding or
// a call that depends on the current row must wait for the template instance.
function staticChartValue(value: unknown): unknown {
 if (!needsRow(value)) return value;
 if (Array.isArray(value)) return value.map(staticChartValue);
 const record = value as Record<string, unknown>;
 if ('@path' in record || '@call' in record) return deferredChartValue;
 return Object.fromEntries(Object.entries(record).map(([key, child]) => [key, staticChartValue(child)]));
}

// Strict schema validation has checked the static fields and positive indices.
function flowIssue({nodes, edges}: FlowChart) {
 if (!edges) return;
 for (const [index, edge] of edges.entries()) {
  const link = `Chat FlowChart edge ${index + 1} (${edge.from} to ${edge.to})`;
  if (edge.from > nodes.length || edge.to > nodes.length) {
   return {property: `edges.${index}`, reason: `${link} is out of range. Number nodes from 1 to ${nodes.length}.`};
  }
  if (edge.to <= edge.from) {
   return {property: `edges.${index}`, reason: `${link} must go forward (from < to). For a retry, end the branch at a node such as "Correct and resubmit".`};
  }
  const siblings = edges.filter(other => other.from === edge.from && other !== edge);
  if (siblings.length && (!edge.label || siblings.some(other => other.label?.trim() === edge.label?.trim() || other.to === edge.to))) {
   return {property: `edges.${index}`, reason: `${link} branches from node ${edge.from}. Give each outgoing branch a distinct label and destination.`};
  }
 }
 // With forward-only edges, every node after the first needs an incoming link.
 const missing = nodes.findIndex((_, i) => i > 0 && !edges.some(edge => edge.to === i + 1));
 if (missing !== -1) return {property: `nodes.${missing}`, reason: `Connect node ${missing + 1} to the flow.`};
}

function chartIssue(body: string, components: ChatComponent[], surface: SurfaceModel): ChatA2uiDiagnostic | undefined {
 const context = new DataContext(surface, '/');
 for (const component of components) {
  let property: string | undefined;
  const resolve = (key: string) => {
   if (component[key] === undefined) return;
   property = key;
   // A present binding with no value must not look like an omitted property.
   return context.resolveDynamicValue<unknown>(staticChartValue(component[key])) ?? null;
  };
  try {
   if (component.component === 'FlowChart') {
    const failure = flowIssue({nodes: component.nodes, edges: component.edges});
    if (failure) return componentIssue(body, component, {code: 'flow-links', ...failure});
   } else if (component.component === 'LineChart' || component.component === 'BarChart') {
    if ((component.values === undefined) === (component.series === undefined)) {
     return componentIssue(body, component, {code: 'chart-data', property: 'values', reason: 'Provide either values or series, never both.'});
    }
    const {failure} = normalizeCartesianChart({
     title: component.title, categories: resolve('categories'), series: resolve('series'), values: resolve('values'),
     yMin: component.yMin, yMax: component.yMax, unit: component.unit,
    });
    if (failure) return componentIssue(body, component, {code: 'chart-data', ...failure});
   } else if (component.component === 'PieChart') {
    const {failure} = normalizePieChart({slices: resolve('slices'), unit: component.unit});
    if (failure) return componentIssue(body, component, {code: 'chart-data', ...failure});
   }
  } catch {
   return componentIssue(body, component, {code: 'chart-data', property, reason: 'Chart data could not be resolved.'});
  }
 }
}

// The strict processor has already checked graph integrity. Use catalog refs
// to count rendered instances, allowing for a template reaching the list cap.
function renderBudget(components: ChatComponent[]) {
 const byID = new Map(components.map(component => [component.id, component]));
 const costs = new Map<string, number>();
 function cost(id: string): number {
  const known = costs.get(id);
  if (known !== undefined) return known;
  const component = byID.get(id);
  if (!component) return Infinity;
  let nodes = 1;
  for (const [child, path] of getComponentReferences(component, chatCatalog.componentRefMap)) {
   nodes += cost(child) * (path.endsWith('.componentId') ? maxItems : 1);
   if (nodes > maxChatInstances) break;
  }
  costs.set(id, nodes);
  return nodes;
 }
 return cost('root') <= maxChatInstances;
}

export function parseChatSurface(body: string): Result {
 const screened = sourceIssue(body);
 if (screened) return {diagnostic: screened};
 let create;
 try {
  const [first, ...extra] = parser.compile(body);
  if (extra.length || !first || first.version !== '1.0' || !('createSurface' in first)) {
   return {diagnostic: {code: 'surface', reason: 'Use one Express root and its initial data.'}};
  }
  create = first;
 } catch (error) { return {diagnostic: compilationIssue(body, error)}; }

 const opening = create.createSurface;
 const {components} = opening;
 if (opening.catalogId !== chatCatalog.id || opening.surfaceId !== chatSurfaceId ||
  Object.keys(opening).some(key => !['catalogId', 'surfaceId', 'components', 'dataModel'].includes(key))) {
  return {diagnostic: {code: 'surface', reason: 'Use the desktop chat catalog without surface directives.'}};
 }
 if (!components?.length || components.length > 40) {
  return {diagnostic: {code: 'component-count', reason: 'Use a root tree with up to 40 components.', limit: 40}};
 }
 return {message: create};
}

// A synchronous consumer can read the validated surface while the processor
// owns it. It may only retain data derived from that surface.
export function inspectChatSurface(body: string, visit?: (message: CreateSurfaceMessage, surface: SurfaceModel) => void): Result {
 const parsed = parseChatSurface(body);
 if (!parsed.message) return parsed;
 return inspectMessage(body, parsed.message, visit);
}

export function streamChatRows(prefix: string) {
 if (!prefix) return;
 const body = prefix + '])';
 if (sourceIssue(body)) return;
 try {
  const stream = parser.openStream({wrapped: false});
  const parts = [...stream.feed(prefix), ...stream.feed('])'), ...stream.close()];
  const [part] = parts;
  if (parts.length !== 1 || part.type !== 'a2ui' || part.a2ui.length !== 1) return;
  const [message] = part.a2ui;
  if (message.version !== '1.0' || !('createSurface' in message)) return;
  const {components, dataModel} = message.createSurface;
  if (dataModel || components?.length !== 1 || !['Table','Status','Metrics'].includes(components[0].component)) return;
  return inspectMessage(body, message).message;
 } catch { return; }
}

function inspectMessage(body: string, create: CreateSurfaceMessage, visit?: (message: CreateSurfaceMessage, surface: SurfaceModel) => void): Result {
 const opening = create.createSurface;
 const components = opening.components!;
 const initial = dataIssue(opening.dataModel, 'dataModel') ?? valueIssue(opening.dataModel, 'dataModel');
 if (initial) return {diagnostic: initial};
 const rootForm = components.some(component => component.id === 'root' && component.component === 'Form');
 const sends = rootForm || components.some(component => chatEvent(component.action) === 'submit');
 for (const component of components) {
  const points = chartPoints(component);
  for (const [key, value] of Object.entries(component)) {
   const directLink = key === 'action' && component.component === 'Button' && openUrlAction(value);
   if (hasOpenUrl(directLink || value)) {
    return {diagnostic: componentIssue(body, component, {code:'chat-catalog', property:key,
     reason:'Use openUrl as the action of a Button.'})};
   }
   const issue = dataIssue(value, key, points) ?? valueIssue(value, key);
   if (issue) return {diagnostic: componentIssue(body, component, issue)};
  }
  const issue = component.component === 'Button' && !chatEvent(component.action) && !openUrlAction(component.action)
   ? {property: 'action', reason: 'Use a set or submit event, or the openUrl action.'}
   : component.component === 'TextField' && component.variant === 'obscured' && sends
    ? {property: 'variant', reason: 'Password fields cannot appear on cards that send answers.'}
    : component.component === 'Form' && (component.id !== 'root' || !components.some(child => formComponents.includes(child.component)))
     ? {reason: 'Legacy Form must be the root and contain an answer field.'}
     : undefined;
  if (issue) return {diagnostic: componentIssue(body, component, {code: 'chat-catalog', ...issue})};
 }
 const processor = new MessageProcessor([chatCatalog], undefined, {version: 'v1.0', validationConfig: chatValidation});
 try {
  try {
   processor.processMessages(create);
  } catch (error) {
   const failure = error as {message?: string; path?: string};
   const reason = failure.message ?? 'Strict validation failed.';
   const path = /^\/components\/(\d+)(?:\/(.*))?$/.exec(failure.path ?? '');
   const component = path ? components[Number(path[1])] : components.find(({id}) => reason.includes(`'${id}'`));
   const property = path ? path[2] : failure.path;
   // Add guidance only after the pinned SDK rejects this catalog argument.
   // Other functions (including calculate) also have an op field.
   const invalidCompare = property?.endsWith('/args/op') && reason.startsWith("Validation failed for function 'compare':");
   const issue = {code: reason.includes('Circular reference') ? 'graph-cycle' : 'strict', property,
    reason: invalidCompare
     ? `${reason}. Chat compare takes op first or by name. For equality use compare("eq",$/selected,"tickets").`
     : reason};
   return {diagnostic: component ? componentIssue(body, component, issue) : issue};
  }
  for (const component of components) {
   if (component.component !== 'Quiz') continue;
   for (const [index, question] of (component.questions as Question[]).entries()) {
    const reason = questionIssue(question);
    if (reason) return {diagnostic: componentIssue(body, component, {code:'quiz-answer', property:'questions.'+index, reason})};
   }
  }
  const grid = gridIssue(body, components);
  if (grid) return {diagnostic: grid};
  if (!renderBudget(components)) {
   return {diagnostic: {code: 'render-budget', component: 'root', property: 'children', reason: 'The tree could render too many instances. Reduce repeated templates or shared children.', limit: maxChatInstances}};
  }
  const surface = processor.model.surfacesMap.get(opening.surfaceId);
  if (surface) {
   const chart = chartIssue(body, components, surface);
   if (chart) return {diagnostic: chart};
   if (visit) visit(create, surface);
  }
  return {message: create};
 } finally { processor.dispose(); }
}

export function compileChatSurface(body: string) {
 return inspectChatSurface(body).message;
}
