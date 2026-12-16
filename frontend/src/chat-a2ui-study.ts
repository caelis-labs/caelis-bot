import {z} from 'zod';

const text = z.string().min(1).max(512).regex(/\S/);
const answer = z.string().min(1).max(160).regex(/^\S(?:[\s\S]*\S)?$/);
const question = z.object({
 prompt: text,
 options: z.array(answer).min(2).max(8).optional(),
 multiple: z.boolean().optional(),
 answer: z.array(answer).min(1).max(8),
 explanation: text.optional(),
}).strict();
export type Question = z.infer<typeof question>;

export const chatQuiz = {
 name: 'Quiz',
 schema: z.object({questions:z.array(question).min(1).max(12)}).strict(),
};
export const chatFlashcard = {
 name: 'Flashcard',
 schema: z.object({front:text, back:text}).strict(),
};

export function questionIssue({options, multiple, answer}: Question) {
 if (new Set(answer).size !== answer.length) return 'Remove duplicate answers.';
 if (!options) return multiple ? 'Provide options for multiple selection.' : undefined;
 if (new Set(options).size !== options.length) return 'Provide distinct options.';
 if (!multiple && answer.length !== 1) return 'Use multiple=true for more than one correct option.';
 if (answer.some(value => !options.includes(value))) return 'Use exact option labels in answer.';
}

export function correct({options, answer}: Question, selected: string[]) {
 if (!options) return answer.includes(selected[0]?.trim());
 return selected.length === answer.length && answer.every(value => selected.includes(value));
}
