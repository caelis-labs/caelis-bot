import {createContext} from 'react';
import type {ChatLink, MediaImage} from './backend/contract';

export const ChatA2uiMediaScope = createContext<{
 links?: ChatLink[];
 images?: MediaImage[];
 files?: readonly File[];
 authoring?: boolean;
}>({});
