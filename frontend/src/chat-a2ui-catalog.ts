import {chatQuiz, chatFlashcard} from './chat-a2ui-study.ts';
import {basicCatalog, ButtonApi, CardApi, ColumnApi, IconApi, ListApi, OpenUrlApi, RowApi, TextApi} from '@a2ui/web_core/catalogs/basic/v1';
import {createFunctionImplementation} from '@a2ui/web_core';
import {ChildSchema, DynamicBooleanSchema, DynamicStringSchema, DynamicValueSchema} from '@a2ui/web_core/v1_0';
import {z} from 'zod';
import {chatFunctions} from './chat-a2ui-functions.ts';
import {maxChartCategories} from './chat-a2ui-chart-data.ts';

export const maxChatInstances = 160;

const statusTones = ['success', 'warning', 'danger'] as const;
const alignment = z.enum(['start', 'center', 'end']);
const spacing = z.enum(['tight', 'normal', 'roomy']);
const gap = spacing.describe('Space between children. Defaults to normal.').optional();
const width = z.enum(['fill', 'compact', 'reading']).describe('Fill the available width or center the group at a compact or reading width.').optional();

export const chatRow = {
 ...RowApi,
 schema: RowApi.schema.extend({
  gap,
  width,
  narrow: z.enum(['stack', 'wrap']).describe('Stack at narrow surface widths, or keep the row with wrapping.').optional(),
 }),
};
export const chatColumn = {...ColumnApi, schema: ColumnApi.schema.extend({gap, width})};
export const chatList = {...ListApi, schema: ListApi.schema.extend({gap})};
export const chatCard = {
 ...CardApi,
 schema: CardApi.schema.extend({
  width,
  padding: spacing.describe('Space around the card contents. Defaults to normal.').optional(),
 }),
};

export const chatIcon = {
 ...IconApi,
 schema: IconApi.schema.extend({
  label: DynamicStringSchema.describe('REF:#/$defs/DynamicString|Optional accessible label for a standalone icon.').optional(),
  variant: z.enum(['inline', 'badge']).describe('Use a small glyph or a larger circular mark.').optional(),
  tone: z.enum(['muted', 'accent', ...statusTones]).optional(),
 }),
};
// Keep the first POC's title variant so saved replies still render.
export const chatText = {
 ...TextApi,
 schema: TextApi.schema.extend({
  variant: z.enum([...TextApi.schema.shape.variant.unwrap().removeDefault().options, 'title', 'heading']).optional(),
  align: alignment.optional(),
  tone: z.enum(statusTones).describe('Optional status emphasis. Include the meaning in the text.').optional(),
  digits: z.boolean().describe('Use tabular numerals.').optional(),
 }),
};

// Keep root Form for replies saved before buttons supported submission.
export const chatForm = {
 name: 'Form',
 schema: CardApi.schema.omit({weight: true}).extend({
  title: z.string().min(1).max(160).describe('The title of the answer form.'),
 }).describe('Legacy root-only answer form. Use a Button with a submit event for new cards.'),
};

export const chatButton = {
 ...ButtonApi,
 allowedChildren: [chatText.name, chatIcon.name],
 schema: ButtonApi.schema.extend({
  child: ChildSchema.describe('REF:#/$defs/Child|Use Text for a visible label or Icon with a button label.'),
  label: DynamicStringSchema.describe('REF:#/$defs/DynamicString|The accessible name of an icon-only button.').optional(),
  shape: z.enum(['rounded', 'round']).optional(),
  fill: z.boolean().describe('Fill the available width.').optional(),
  align: alignment.describe('Label alignment inside the button.').optional(),
  tone: z.enum(['neutral', 'muted', 'accent', ...statusTones]).optional(),
  selected: DynamicBooleanSchema.describe('REF:#/$defs/DynamicBoolean|Whether this toggle button is selected.').optional(),
  enabled: DynamicBooleanSchema.describe('REF:#/$defs/DynamicBoolean|Allow this action only while this condition is true.').optional(),
 }),
};
export const chatGrid = {
 name: 'Grid',
 schema: RowApi.schema.pick({children: true}).extend({
  columns: z.number().int().min(1).max(maxChatInstances).describe('Number of equal-width columns.'),
  gap,
  maxWidth: z.number().int().positive().describe('Maximum width in CSS pixels.').optional(),
  accent: z.enum(['orange', ...statusTones]).describe('Optional themed accent for this grid. Orange keeps the legacy palette.').optional(),
 }).strict(),
};
export const chatCell = {
 name: 'Cell',
 schema: CardApi.schema.pick({child: true}).extend({
  span: z.number().int().min(1).max(maxChatInstances).describe('Number of grid columns to span.'),
 }).strict(),
};
const protoLabel = z.string().trim().min(1).max(240);
const child = ChildSchema.describe('REF:#/$defs/Child');
export const chatToolbar = {
 name: 'Toolbar',
 schema: z.object({title: protoLabel, child}).strict(),
};
export const chatSetting = {
 name: 'Setting',
 schema: z.object({label: protoLabel, child, description: protoLabel.optional()}).strict(),
};
export const chatDisclosure = {
 name: 'Disclosure',
 schema: z.object({title: protoLabel, child, open: z.boolean().optional()}).strict(),
};
export const chatCodeBlock = {
 name: 'CodeBlock',
 schema: z.object({code: z.string().min(1).max(8192)}).strict(),
};

export const chatShow = {
 name: 'Show',
 schema: z.object({
  when: DynamicBooleanSchema.describe('REF:#/$defs/DynamicBoolean|Show the child only while this condition is true.'),
  child: ChildSchema.describe('REF:#/$defs/Child'),
 }).strict(),
};
const state = z.enum(['done', 'running', 'pending', 'blocked', 'failed']);
export type StatusState = z.infer<typeof state>;
export const chatStatus = {
 name: 'Status',
 schema: z.object({
  rows: z.array(z.tuple([state, protoLabel])).min(1).max(12),
 }).strict(),
};
export const chatMetrics = {
 name: 'Metrics',
 schema: z.object({
  rows: z.array(z.tuple([protoLabel, protoLabel])).min(1).max(12),
 }).strict(),
};
export const chatDetails = {
 name: 'Details',
 schema: z.object({title: protoLabel, body: z.string().trim().min(1).max(8192)}).strict(),
};
export const chatTable = {
 name: 'Table',
 schema: z.object({
  headers: z.array(z.string().min(1)).min(1).max(12),
  rows: DynamicValueSchema.describe('REF:#/$defs/DynamicValue|Rows of cell values in header order.'),
 }).strict(),
};

const label = z.string().max(160).trim().min(1);
const step = z.number().int().positive();
export const chatFlowChart = {
 name: 'FlowChart',
 schema: z.object({
  nodes: z.array(label).min(1).max(12),
  edges: z.array(z.object({from: step, to: step, label: label.optional()}).strict()).max(12)
   .describe('Forward links by node number starting at 1. Omit for a linear flow.').optional(),
  title: label.optional(),
 }).strict(),
};
export const chatTimeline = {
 name: 'Timeline',
 schema: z.object({
  events: z.array(z.object({date: label, title: label, detail: z.string().max(500).trim().min(1).optional()}).strict()).min(1).max(12),
  title: label.optional(),
 }).strict(),
};

export type FlowChart = z.infer<typeof chatFlowChart.schema>;
export type Timeline = z.infer<typeof chatTimeline.schema>;

const cartesianSchema = z.object({
 title: z.string().min(1).max(160).describe('Optional chart title.').optional(),
 categories: DynamicValueSchema.describe(`REF:#/$defs/DynamicValue|Ordered array of 1 to ${maxChartCategories} inline category labels.`),
 series: DynamicValueSchema.describe('REF:#/$defs/DynamicValue|Array of 1 to 6 series objects {name, values, tone?}.').optional(),
 unit: z.string().min(1).max(24).describe('Optional value unit suffix, such as % or ms.').optional(),
 yMin: z.number().describe('Optional lower bound for the vertical axis.').optional(),
 yMax: z.number().describe('Optional upper bound for the vertical axis.').optional(),
 showValues: z.boolean().describe('Show numeric labels when space allows.').optional(),
 weight: z.number().describe('Relative weight within a Row or Column.').optional(),
 // Append to preserve existing positional calls.
 values: DynamicValueSchema.describe('REF:#/$defs/DynamicValue|Single series of numbers matching categories. Omit series.').optional(),
}).strict();
export const chatLineChart = {name: 'LineChart', schema: cartesianSchema};
export const chatBarChart = {name: 'BarChart', schema: cartesianSchema};

export const chatPieChart = {
 name: 'PieChart',
 schema: z.object({
  title: z.string().min(1).max(160).describe('Optional chart title.').optional(),
  slices: DynamicValueSchema.describe('REF:#/$defs/DynamicValue|Array of 1 to 12 slice objects {label, value, tone?} with non-negative numeric values and positive total.'),
  unit: z.string().min(1).max(24).describe('Optional value unit suffix, such as TB or %.').optional(),
  donut: z.boolean().describe('Render as a ring chart with the total in the center.').optional(),
  showPercent: z.boolean().describe('Show share percentages in the legend. Defaults to true.').optional(),
  weight: z.number().describe('Relative weight within a Row or Column.').optional(),
 }).strict(),
};

// Compilation and text-channel projection never perform URL actions. The chat
// renderer binds this standard action to the existing native/browser bridge.
const openUrlDefinition = createFunctionImplementation(OpenUrlApi, () => undefined);

export const formComponents = ['TextField', 'CheckBox', 'ChoicePicker', 'Slider'];
export const chatCatalog = basicCatalog.derive({
 catalogId: 'https://caelis.dev/catalogs/chat-preview',
 components: [chatQuiz, chatFlashcard, chatToolbar, chatSetting, chatDisclosure, chatCodeBlock, chatText, chatRow, chatColumn, chatList, chatCard, 'Tabs', 'Divider', chatIcon, 'Image', ...formComponents, chatForm, chatButton, chatGrid, chatCell, chatShow, chatStatus, chatMetrics, chatDetails, chatTable, chatFlowChart, chatTimeline, chatLineChart, chatBarChart, chatPieChart],
 functions: ['required', 'length', 'numeric', 'email', 'regex', 'formatString', 'formatNumber', 'formatCurrency', 'formatDate', 'pluralize', 'and', 'or', 'not', openUrlDefinition, ...chatFunctions],
});
