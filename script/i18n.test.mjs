import { test } from 'node:test';
import assert from 'node:assert/strict';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { english, chinese } from '../frontend/src/i18n/catalogs.ts';
import { formatMessage, newerLanguage, translator } from '../frontend/src/i18n/core.ts';
import { validateCatalogs, checkCatalogs } from './i18n-catalogs.mjs';

test('all shared catalogs have matching keys, forms and placeholders',()=>{
 checkCatalogs();
 validateCatalogs({files:{one:'{count} file for {name}',other:'{count} files for {name}'}},{files:{other:'{name} 的 {count} 个文件'}});
 for(const bad of [{},{ok:'{different}'},{ok:''}])assert.throws(()=>validateCatalogs({ok:'{name}'},bad));
 assert.throws(()=>validateCatalogs({files:{other:'{count} files'}},{files:{other:'{count} 个文件'}}));
 // Check every current message through the production formatter in both languages.
 for(const [locale,catalog] of [['en',english],['zh-CN',chinese]])for(const [ns,entries] of Object.entries(catalog))for(const [key,message] of Object.entries(entries)) {
  if(typeof message==='string')assert.equal(formatMessage(locale,`${ns}.${key}`),message);
 }
});

test('substitution is nonrecursive plain text; fallback and cardinal plurals are deterministic',()=>{
 const en={test:{hello:'Hello {name}',files:{one:'{count} file',other:'{count} files'}}};
 const zh={test:{hello:'你好，{name}',files:{other:'{count} 个文件'}}};
 const catalogs={en,'zh-CN':zh};
 assert.equal(formatMessage('en','test.hello',{name:'{count}',count:3},catalogs),'Hello {count}');
 for(const [count,expected] of [[0,'0 files'],[1,'1 file'],[2,'2 files'],[-1,'-1 file'],[1.5,'1.5 files']])assert.equal(formatMessage('en','test.files',{count},catalogs),expected);
 assert.equal(formatMessage('zh-CN','test.files',{count:1},catalogs),'1 个文件');
 assert.throws(()=>formatMessage('en','test.files',{},catalogs));
 assert.equal(formatMessage('zh-CN','test.hello',{name:'N'},{en,'zh-CN':{}}),'Hello N');
 assert.equal(formatMessage('en','test.absent',{},catalogs),'test.absent');
 const text=formatMessage('en','test.hello',{name:'<img onerror="alert(1)">'},catalogs);
 const html=renderToStaticMarkup(React.createElement('p',null,text));
 assert.ok(html.includes('&lt;img'));assert.ok(!html.includes('<img'));
});

test('late responses cannot undo a cross-window language change; formatting respects locale and explicit timezone',()=>{
 const latest={preference:'zh-CN',locale:'zh-CN',revision:3};
 assert.equal(newerLanguage(latest,{preference:'en',locale:'en',revision:2}),latest);
 assert.equal(translator('en').number(1234.5),'1,234.5');
 const time=Date.UTC(2026,8,24,16,30);
 assert.equal(translator('en').date(time,{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}),'09/25/2026');
 assert.equal(translator('zh-CN').date(time,{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'}),'2026/09/25');
});

test('approval translation changes only Bot copy, preserving raw labels and decision identity',async()=>{
 const {approvalChoice,approvalResult,approvalTitle}=await import('../frontend/src/approval-presentation.ts');
 const native={id:'native-allow',label:'chat.allowOnce',scope:'allow_once',details:'原始参数'};
 for(const locale of ['en','zh-CN'])assert.equal(approvalChoice(native,locale),native.label);
 const named={...native,labelKey:'chat.allowOnce'};
 for(const locale of ['en','zh-CN'])assert.equal(approvalChoice(named,locale),native.label);
 const choice={...named,label:''};
 assert.equal(approvalChoice(choice,'en'),'Allow once');
 assert.equal(approvalChoice(choice,'zh-CN'),'允许这一次');
	const computerUse=[
	 {id:'accept',labelKey:'chat.allowOnce',scope:'once'},
	 {id:'accept-session',labelKey:'chat.allowSession',scope:'session'},
	 {id:'accept-always',labelKey:'chat.allowAlways',scope:'always'},
	 {id:'cancel',labelKey:'chat.decline',scope:'deny'},
	];
	assert.deepEqual(computerUse.map(c=>approvalChoice(c,'en')),['Allow once','Allow for this session','Always allow','Decline']);
	assert.deepEqual(computerUse.map(c=>approvalChoice(c,'zh-CN')),['允许这一次','允许本次会话','总是允许','拒绝']);
	assert.deepEqual(computerUse.map(c=>c.id),['accept','accept-session','accept-always','cancel']);
 assert.equal(choice.id,'native-allow');
 assert.equal(choice.details,'原始参数');
 const value={id:'same-request',title:'原始 Server {name}',titleKey:'chat.serverConfirmationRequired',description:'模型的原因',action:'echo 中文',target:'/private/原始'};
 const before=structuredClone(value);
 assert.equal(approvalTitle(value,'en'),'原始 Server {name} needs your confirmation');
 assert.equal(approvalTitle(value,'zh-CN'),'原始 Server {name} 需要确认');
 assert.deepEqual(value,before);
 assert.equal(approvalTitle({...value,titleKey:'unknown.key'},'en'),value.title);
 const resolved={...value,status:'resolved'};
 assert.equal(approvalResult(resolved,'zh-CN'),'已处理');
 assert.equal(approvalResult({...resolved,resolution:{choiceId:'accept-session',outcome:'allowed',scope:'session'}},'en'),'Allowed (this session)');
 assert.equal(approvalResult({...resolved,resolution:{choiceId:'accept-always',outcome:'allowed',scope:'always'}},'zh-CN'),'已允许（始终）');
 assert.equal(approvalResult({...resolved,resolution:{choiceId:'decline',outcome:'declined',scope:'deny'}},'zh-CN'),'已拒绝');
 assert.equal(approvalResult({...resolved,resolution:{choiceId:'cancel',outcome:'cancelled',scope:'deny'}},'en'),'Cancelled');
});
