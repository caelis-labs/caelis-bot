#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import "../internal/desktop/native_darwin.h"
@interface DesktopSettingsPreview:NSObject<NSApplicationDelegate,WKScriptMessageHandler,NSWindowDelegate>
@property NSWindow *chat;
@property NSWindow *settings;
@property WKWebView *chatWeb;
@property WKWebView *settingsWeb;
@property NSString *url;
@property NSString *evidence;
@property NSMenu *captureMenu;
@property BOOL captureEnabled;
@property NSMutableArray *timings;
@property BOOL autorun;
@end
@implementation DesktopSettingsPreview
- (NSWindow *)window:(BOOL)settings {
 CGFloat chatWidth=640;const char *width=getenv("BOT_SETTINGS_PREVIEW_WIDTH");if(width)chatWidth=MAX(300,MIN(1400,atof(width)));
 NSWindow *window=[[NSWindow alloc] initWithContentRect:NSMakeRect(170,120,settings?1040:chatWidth,settings?740:700) styleMask:NSWindowStyleMaskTitled|NSWindowStyleMaskClosable|NSWindowStyleMaskResizable|NSWindowStyleMaskMiniaturizable backing:NSBackingStoreBuffered defer:NO];
 window.title=settings?@"Caelis Bot Dev — 设置（合成数据）":@"Caelis Bot Dev — 聊天（合成数据）";window.releasedWhenClosed=NO;window.delegate=self;
 WKWebViewConfiguration *config=[WKWebViewConfiguration new];[config.userContentController addScriptMessageHandler:self name:@"navigation"];
 WKWebView *web=[[WKWebView alloc] initWithFrame:window.contentView.bounds configuration:config];web.autoresizingMask=NSViewWidthSizable|NSViewHeightSizable;window.contentView=web;
 if(settings)self.settingsWeb=web;else self.chatWeb=web;

 const char *machines=getenv("BOT_SETTINGS_PREVIEW_MACHINES");
 NSString *extra=machines?[NSString stringWithFormat:@"&section=machines&machines=%s",machines]:@"";
 [web loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:[self.url stringByAppendingFormat:@"?surface=%@&chrome=native%@",settings?@"settings":@"chat",extra]]]];
 return window;
}
- (void)applicationDidFinishLaunching:(NSNotification *)notification {
 self.timings=[NSMutableArray new];self.autorun=getenv("BOT_SETTINGS_AUTORUN")!=NULL;
 self.chat=[self window:NO];self.settings=[self window:YES];[self.chat makeKeyAndOrderFront:nil];[NSApp activateIgnoringOtherApps:YES];
 NSMenu *main=[NSMenu new];NSMenuItem *root=[NSMenuItem new];[main addItem:root];NSMenu *menu=[NSMenu new];root.submenu=menu;
 NSArray *titles=@[@"Connections",@"Plugins",@"Slow refresh",@"Fail Codex refresh",@"Native navigation regression",@"Save evidence",@"Quit fixture",@"Chat read failure",@"Recover chat read",@"Unknown send fixture",@"Renderer failure",@"Toggle appearance",@"Narrow settings",@"Wide settings",@"Mixed connections",@"Incoming connection only",@"No connections",@"Pending incoming request",@"Connection read failure"];
 for(NSUInteger i=0;i<titles.count;i++){NSMenuItem *item=[menu addItemWithTitle:titles[i] action:@selector(command:) keyEquivalent:@""];item.tag=i;item.target=self;if(i==5)item.keyEquivalent=@"s";}
 NSMenuItem *editRoot=[main addItemWithTitle:@"Edit" action:nil keyEquivalent:@""];NSMenu *edit=[NSMenu new];editRoot.submenu=edit;
 [edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
 NSMenuItem *redo=[edit addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"z"];redo.keyEquivalentModifierMask=NSEventModifierFlagCommand|NSEventModifierFlagShift;
 [edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
 [edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
 [edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
 [edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
 NSApp.mainMenu=main;
 NSMenuItem *captureRoot=[main addItemWithTitle:@"Capture menu fixture" action:nil keyEquivalent:@""];
 self.captureMenu=[NSMenu new];self.captureMenu.autoenablesItems=NO;captureRoot.submenu=self.captureMenu;
 self.captureEnabled=YES;
 NSMenuItem *toggle=[self.captureMenu addItemWithTitle:@"Toggle screenshot feature" action:@selector(toggleCapture:) keyEquivalent:@""];toggle.target=self;
 bot_capture_menu_add((__bridge void *)self.captureMenu,(__bridge void *)self,YES,"截图");
 if(self.autorun)dispatch_after(dispatch_time(DISPATCH_TIME_NOW,3*NSEC_PER_SEC),dispatch_get_main_queue(),^{[self regression];});
 // Exercise the same native item and separator used by the menu-bar host.
 NSCAssert(self.captureMenu.itemArray.count==3,@"exactly one screenshot command");
 bot_capture_menu_enabled((__bridge void *)self.captureMenu,NO);
 NSCAssert([self.captureMenu itemWithTag:2201].hidden && [self.captureMenu itemWithTag:2202].hidden,@"disabled capture hidden");
 bot_capture_menu_enabled((__bridge void *)self.captureMenu,YES);
 NSCAssert(![self.captureMenu itemWithTag:2201].hidden,@"enabled capture restored");
 if(getenv("BOT_SETTINGS_MODEL_PICKER")){
  [self.chat orderOut:nil];
  [self.settings makeKeyAndOrderFront:nil];
  [self loadModelPickerFixture:0];
 }
 if(getenv("BOT_REMOTE_UI_MATRIX")){[self.chat orderOut:nil];[self.settings makeKeyAndOrderFront:nil];[self remoteMatrix:0];}
}

- (void)loadModelPickerFixture:(NSUInteger)index {
 BOOL onboarding=index==4, gateway=index>=5, narrow=index>=2, dark=index%2==0;
 NSString *surface=onboarding?@"onboarding":@"settings", *theme=dark?@"dark":@"light";
 NSSize size=narrow?NSMakeSize(322,640):NSMakeSize(1040,760);
 if(gateway)size=dark?NSMakeSize(360,560):NSMakeSize(640,628);
 [self.settings setContentSize:size];
 self.settings.appearance=[NSAppearance appearanceNamed:dark?NSAppearanceNameDarkAqua:NSAppearanceNameAqua];
 NSURL *url=[NSURL URLWithString:[self.url stringByAppendingFormat:@"?surface=%@&picker=1&theme=%@&case=%lu%@",surface,theme,index,gateway?@"&section=setup&gateway=1":@""]];
 [self.settingsWeb loadRequest:[NSURLRequest requestWithURL:url]];
 [self checkModelPicker:index attempt:0];
}
- (void)checkModelPicker:(NSUInteger)index attempt:(NSUInteger)attempt {
 NSString *ready=[NSString stringWithFormat:@"new URL(location.href).searchParams.get('case')==='%lu'&&typeof window.runModelPickerFixture==='function'",index];
 [self.settingsWeb evaluateJavaScript:ready completionHandler:^(id value,NSError *error){
  if(![value boolValue]){
   if(attempt>=100){
    [self.settingsWeb evaluateJavaScript:@"JSON.stringify({url:location.href,ready:document.readyState,root:!!document.querySelector('#root'),fixture:typeof window.runModelPickerFixture,calls:window.fixtureCalls})" completionHandler:^(id data,NSError *readError){
     if(data)[data writeToFile:[self.evidence stringByAppendingPathComponent:@"native-model-picker-timeout.json"] atomically:YES encoding:NSUTF8StringEncoding error:nil];
     [self finishModelPicker:readError.localizedDescription?:@"fixture content did not render"];
    }];
    return;
   }
   dispatch_after(dispatch_time(DISPATCH_TIME_NOW,100*NSEC_PER_MSEC),dispatch_get_main_queue(),^{[self checkModelPicker:index attempt:attempt+1];});
   return;
  }
  BOOL onboarding=index==4;
  NSString *name=onboarding?@"native-model-onboarding":[NSString stringWithFormat:@"native-model-picker-%@-%@",index<2?@"wide":@"narrow",index%2?@"light":@"dark"];
  if(index>=5)name=index==5?@"gateway-light":@"gateway-narrow-dark";
  NSDictionary *args=@{@"onboarding":@(onboarding)};
  [self.settingsWeb callAsyncJavaScript:@"return await window.runModelPickerFixture('capture',onboarding)" arguments:args inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:^(id capture,NSError *captureError){
   if(captureError){[self finishModelPicker:[NSString stringWithFormat:@"%@ %@",captureError.localizedDescription,captureError.userInfo]];return;}
   [self.settingsWeb takeSnapshotWithConfiguration:nil completionHandler:^(NSImage *image,NSError *snapshotError){
    if(!image){[self finishModelPicker:@"fixture snapshot failed"];return;}
    NSBitmapImageRep *bitmap=[[NSBitmapImageRep alloc] initWithData:image.TIFFRepresentation];
    [[bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[self.evidence stringByAppendingPathComponent:[name stringByAppendingString:@".png"]] atomically:YES];
    [self.settingsWeb callAsyncJavaScript:@"return await window.runModelPickerFixture('verify',onboarding)" arguments:args inFrame:nil inContentWorld:WKContentWorld.pageWorld completionHandler:^(id result,NSError *verifyError){
     if(verifyError){[self finishModelPicker:[NSString stringWithFormat:@"%@ %@",verifyError.localizedDescription,verifyError.userInfo]];return;}
     NSData *json=[NSJSONSerialization dataWithJSONObject:@{@"capture":capture,@"readback":result} options:NSJSONWritingPrettyPrinted error:nil];
     if(![json writeToFile:[self.evidence stringByAppendingPathComponent:[name stringByAppendingString:@".json"]] atomically:YES]){
      [self finishModelPicker:@"fixture readback could not be saved"];return;
     }
     if(index==6)[self finishModelPicker:@"passed"];else [self loadModelPickerFixture:index+1];
    }];
   }];
  }];
 }];
}
- (void)finishModelPicker:(NSString *)result {
 [result writeToFile:[self.evidence stringByAppendingPathComponent:@"model-picker-result.txt"] atomically:YES encoding:NSUTF8StringEncoding error:nil];
 [NSApp terminate:nil];
}

// Own synthetic WKWebView acceptance only; never attaches to a user's window.
- (void)remoteMatrix:(NSUInteger)index {
 NSArray *states=getenv("BOT_REMOTE_NEXT_UI_MATRIX")?@[@"empty",@"list",@"add",@"ssh-add",@"ssh-config",@"ssh-preview",@"pending-add",@"ssh-auth",@"incoming"]:getenv("BOT_SSH_UI_MATRIX")?@[@"ssh-add",@"ssh-config",@"ssh-auth",@"ssh-error"]:@[@"empty",@"list",@"add",@"pending",@"incoming",@"unknown",@"list-error",@"receive-error",@"approval-recovery"];
 NSUInteger sizes=getenv("BOT_REMOTE_NEXT_UI_MATRIX")?3:2;
 if(index>=states.count*sizes*2){[@"passed" writeToFile:[self.evidence stringByAppendingPathComponent:@"matrix-result.txt"] atomically:YES encoding:NSUTF8StringEncoding error:nil];[NSApp terminate:nil];return;}
 NSUInteger group=index/states.count;NSString *theme=group/sizes?@"dark":@"light",*size=group%sizes==2?@"narrow":group%sizes?@"compact":@"large",*state=states[index%states.count];
 [self.settings setContentSize:group%sizes==2?NSMakeSize(620,720):group%sizes?NSMakeSize(900,680):NSMakeSize(1280,900)];
 self.settings.appearance=[NSAppearance appearanceNamed:group/sizes?NSAppearanceNameDarkAqua:NSAppearanceNameAqua];
 NSString *machines=[@[@"list",@"pending",@"unknown"] containsObject:state]?state:[state isEqual:@"list-error"]?@"error":@"empty";
 NSString *extra=[state isEqual:@"incoming"]||[state isEqual:@"approval-recovery"]?@"&inbox=pending":@"";
 if([state isEqual:@"approval-recovery"])extra=[extra stringByAppendingString:@"&pairingError=worker_login_required"];
 if([state isEqual:@"receive-error"])extra=@"&receiveIssue=worker_peer_state_unsupported";
 NSURLComponents *url=[NSURLComponents componentsWithString:self.url];url.query=[NSString stringWithFormat:@"surface=settings&section=machines&chrome=native&theme=%@&machines=%@%@",theme,machines,extra];
 [self.settingsWeb loadRequest:[NSURLRequest requestWithURL:url.URL]];
 [self remoteReady:index attempt:0];
}
- (void)remoteReady:(NSUInteger)index attempt:(NSUInteger)attempt {
 dispatch_after(dispatch_time(DISPATCH_TIME_NOW,100*NSEC_PER_MSEC),dispatch_get_main_queue(),^{
  [self.settingsWeb evaluateJavaScript:@"!!document.querySelector('.remote-add') && !document.querySelector('.remote-empty[role=status]')" completionHandler:^(id value,NSError *error){
   if(![value boolValue]){if(attempt<100){[self remoteReady:index attempt:attempt+1];return;}[@"load failed" writeToFile:[self.evidence stringByAppendingPathComponent:@"matrix-failure.txt"] atomically:YES encoding:NSUTF8StringEncoding error:nil];[NSApp terminate:nil];return;}
   NSArray *states=getenv("BOT_REMOTE_NEXT_UI_MATRIX")?@[@"empty",@"list",@"add",@"ssh-add",@"ssh-config",@"ssh-preview",@"pending-add",@"ssh-auth",@"incoming"]:getenv("BOT_SSH_UI_MATRIX")?@[@"ssh-add",@"ssh-config",@"ssh-auth",@"ssh-error"]:@[@"empty",@"list",@"add",@"pending",@"incoming",@"unknown",@"list-error",@"receive-error",@"approval-recovery"];
   NSString *state=states[index%states.count];NSString *script=@"true";
   if([state hasPrefix:@"ssh-"])script=@"document.querySelector('.remote-add').click();setTimeout(()=>document.querySelector('.remote-methods button:last-child').click(),50);setTimeout(()=>{const state=location.search.includes('SSH_CONFIG');},100)";
   if([state isEqual:@"ssh-config"]||[state isEqual:@"ssh-error"])script=@"document.querySelector('.remote-ssh-entry').click()";
   if([state isEqual:@"ssh-auth"])script=@"document.querySelector('.remote-add').click();setTimeout(()=>document.querySelector('.remote-methods button:last-child').click(),30);setTimeout(()=>{const trigger=document.querySelector('.remote-bot-dialog [aria-label=\"SSH 连接\"]');trigger.click();const choose=()=>{const item=document.getElementById(trigger.getAttribute('aria-controls'))?.querySelector('[role=menuitemradio]');if(item){item.click();setTimeout(()=>document.querySelector('.remote-dialog-footer .primary').click(),50)}else setTimeout(choose,40)};choose();},100)";
   if([state isEqual:@"ssh-preview"])script=@"document.querySelector('.remote-ssh-entry').click();setTimeout(()=>document.querySelector('.remote-config-list li button').click(),80)";
   if([state isEqual:@"pending-add"])script=@"document.querySelector('.remote-add').click();setTimeout(()=>{const el=document.querySelector('.remote-bot-dialog input');Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(el,'192.168.1.25');el.dispatchEvent(new Event('input',{bubbles:true}));},60);setTimeout(()=>document.querySelector('.remote-dialog-footer .primary').click(),120)";
   if([state isEqual:@"add"])script=@"document.querySelector('.remote-add').click()";
   if([state isEqual:@"incoming"]||[state isEqual:@"approval-recovery"])script=@"document.querySelector('.remote-machine-list .machine-row').click()";
   if([state isEqual:@"unknown"])script=@"document.querySelector('.machine-row').click()";
   [self.settingsWeb evaluateJavaScript:script completionHandler:^(id ignored,NSError *err){
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW,200*NSEC_PER_MSEC),dispatch_get_main_queue(),^{
     if([state isEqual:@"approval-recovery"]){[self.settingsWeb evaluateJavaScript:@"document.querySelector('.remote-request-actions .primary').click()" completionHandler:^(id ignored,NSError *err){dispatch_after(dispatch_time(DISPATCH_TIME_NOW,200*NSEC_PER_MSEC),dispatch_get_main_queue(),^{[self remoteSnapshot:index state:state];});}];}
     else if([state isEqual:@"ssh-error"]){[self.settingsWeb evaluateJavaScript:@"window.fixtureSSHReadFailure=true;document.querySelector('.remote-config-list li button').click()" completionHandler:^(id ignored,NSError *err){dispatch_after(dispatch_time(DISPATCH_TIME_NOW,200*NSEC_PER_MSEC),dispatch_get_main_queue(),^{[self remoteSnapshot:index state:state];});}];}
     else [self remoteSnapshotReady:index state:state attempt:0];
    });
   }];
  }];
 });
}
- (void)remoteSnapshotReady:(NSUInteger)index state:(NSString *)state attempt:(NSUInteger)attempt {
 NSString *selector=[state isEqual:@"ssh-auth"]?@".remote-ssh-auth":[state isEqual:@"ssh-preview"]?@".remote-config-preview":[state isEqual:@"pending-add"]?@".remote-connection-state":[state isEqual:@"ssh-config"]?@".remote-config-list":@".settings-toolbar";
 [self.settingsWeb evaluateJavaScript:[NSString stringWithFormat:@"!!document.querySelector('%@')",selector] completionHandler:^(id value,NSError *error){if([value boolValue]){[self remoteSnapshot:index state:state];return;}if(attempt>=80){[[NSString stringWithFormat:@"target state did not render: %@",state] writeToFile:[self.evidence stringByAppendingPathComponent:@"matrix-failure.txt"] atomically:YES encoding:NSUTF8StringEncoding error:nil];[NSApp terminate:nil];return;}dispatch_after(dispatch_time(DISPATCH_TIME_NOW,100*NSEC_PER_MSEC),dispatch_get_main_queue(),^{[self remoteSnapshotReady:index state:state attempt:attempt+1];});}];
}
- (void)remoteSnapshot:(NSUInteger)index state:(NSString *)state {
 NSUInteger sizes=getenv("BOT_REMOTE_NEXT_UI_MATRIX")?3:2, group=index/(getenv("BOT_REMOTE_NEXT_UI_MATRIX")?9:getenv("BOT_SSH_UI_MATRIX")?4:9);NSString *name=[NSString stringWithFormat:@"native-%@-%@-%@",group/sizes?@"dark":@"light",group%sizes==2?@"narrow":group%sizes?@"compact":@"large",state];
 [self.settingsWeb takeSnapshotWithConfiguration:nil completionHandler:^(NSImage *image,NSError *error){
  if(!image){[@"snapshot failed" writeToFile:[self.evidence stringByAppendingPathComponent:@"matrix-failure.txt"] atomically:YES encoding:NSUTF8StringEncoding error:nil];[NSApp terminate:nil];return;}
  NSBitmapImageRep *bitmap=[[NSBitmapImageRep alloc] initWithData:image.TIFFRepresentation];[[bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[self.evidence stringByAppendingPathComponent:[name stringByAppendingString:@".png"]] atomically:YES];
  [self.settingsWeb evaluateJavaScript:@"JSON.stringify({text:document.querySelector('.settings-main').innerText,dialog:document.querySelector('.remote-bot-dialog,.remote-requests-dialog,.remote-ssh-config-dialog')?.innerText,overflow:document.documentElement.scrollWidth>innerWidth,calls:fixtureCalls})" completionHandler:^(id value,NSError *error){if(value)[value writeToFile:[self.evidence stringByAppendingPathComponent:[name stringByAppendingString:@".json"]] atomically:YES encoding:NSUTF8StringEncoding error:nil];[self remoteMatrix:index+1];}];
 }];
}
- (void)startCapture:(id)sender { /* Synthetic fixture never captures the screen. */ }
- (void)toggleCapture:(id)sender {
 self.captureEnabled=!self.captureEnabled;
 bot_capture_menu_enabled((__bridge void *)self.captureMenu,self.captureEnabled);
}
- (void)show:(BOOL)settings {
 NSWindow *next=settings?self.settings:self.chat;
 WKWebView *web=settings?self.settingsWeb:self.chatWeb;
 if(!next.visible)[web evaluateJavaScript:settings?@"window.dispatchEvent(new CustomEvent('settings-open',{detail:{section:'connections'}}))":@"window.dispatchEvent(new CustomEvent('history-open',{detail:{preservePosition:true}}))" completionHandler:nil];
 [next makeKeyAndOrderFront:nil];
}
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
 if([message.body isEqual:@"settings"])[self show:YES];
 if([message.body isEqual:@"chat"])[self show:NO];
 if([message.body isEqual:@"hide"])[self windowShouldClose:message.webView==self.settingsWeb?self.settings:self.chat];
}
- (void)command:(NSMenuItem *)item {
 if(item.tag>=14&&item.tag<=18){
  NSArray *states=@[@"machines=list&sources=yes&inbox=pending",@"machines=empty&sources=yes",@"machines=empty",@"machines=empty&inbox=pending",@"machines=error"];
  NSURLComponents *url=[NSURLComponents componentsWithString:self.url];url.query=[@"surface=settings&section=machines&chrome=native&" stringByAppendingString:states[item.tag-14]];
  [self.settingsWeb loadRequest:[NSURLRequest requestWithURL:url.URL]];[self.settings makeKeyAndOrderFront:nil];return;
 }

 if(item.tag==11){self.settings.appearance=[NSAppearance appearanceNamed:[self.settings.effectiveAppearance.name isEqual:NSAppearanceNameDarkAqua]?NSAppearanceNameAqua:NSAppearanceNameDarkAqua];return;}
 if(item.tag==12||item.tag==13){[self.settings setContentSize:item.tag==12?NSMakeSize(620,720):NSMakeSize(1040,740)];return;}
 if(item.tag==6){[NSApp terminate:nil];return;}
 if(item.tag==5){[self capture];return;}
 if(item.tag==4){[self regression];return;}
 if(item.tag>=7){[self show:NO];NSArray *scripts=@[@"fixtureChatFailure(true)",@"fixtureChatFailure(false)",@"fixtureUnknownSend=true",@"window.dispatchEvent(new Event('fixture-render-failure'))"];
  [self.chatWeb evaluateJavaScript:scripts[item.tag-7] completionHandler:nil];return;}
 [self show:YES];
 NSArray *scripts=@[@"fixtureNavigate('connections')",@"fixtureNavigate('plugins')",@"fixtureRefreshDelay=5000;fixtureNavigate('connections');Array.from(document.querySelectorAll('button')).find(b=>b.textContent==='重新检测')?.click()",@"fixtureRuntimeFailure='codex';fixtureNavigate('connections');Array.from(document.querySelectorAll('button')).find(b=>b.textContent==='重新检测')?.click()"];
 [self.settingsWeb evaluateJavaScript:scripts[item.tag] completionHandler:nil];
}
- (void)sampleOpen:(NSInteger)index completion:(void (^)(void))completion {
 NSTimeInterval start=NSDate.date.timeIntervalSince1970*1000;
 [self.chatWeb evaluateJavaScript:@"document.querySelector('.chat-settings').click()" completionHandler:^(id value,NSError *error){
  NSTimeInterval click=NSDate.date.timeIntervalSince1970*1000-start;
  [self.settingsWeb evaluateJavaScript:@"JSON.stringify({body:!!document.querySelector('.settings-main'),knownConfiguration:!!document.querySelector('.runtime-model-summary[aria-busy=false]'),settingsOnlyReturn:!!document.querySelector('.settings-navigation')})" completionHandler:^(id result,NSError *err){
   [self.timings addObject:@{@"open":@(index),@"clickRoundTripMS":@(click),@"bodyReadbackMS":@(NSDate.date.timeIntervalSince1970*1000-start),@"windowVisible":@(self.settings.visible),@"chatStillVisible":@(self.chat.visible),@"body":result?:@""}];
   [self.settings performClose:nil];
   if(completion)completion();
  }];
 }];
}
- (void)regression {
 [self show:NO];
 [self.chatWeb evaluateJavaScript:@"(()=>{const scroll=document.querySelector('.chat-scroll');scroll.scrollTop=140;window.fixtureBefore={draft:document.querySelector('.composer-editor')?.innerText,files:document.body.innerText.includes('fixture-notes.txt'),scroll:scroll.scrollTop};window.fixtureComposer=document.querySelector('.composer-editor');return true})()" completionHandler:^(id before,NSError *error){
  [self sampleOpen:1 completion:^{[self sampleOpen:2 completion:^{
   [self.chatWeb evaluateJavaScript:@"JSON.stringify({before:fixtureBefore,after:{draft:document.querySelector('.composer-editor')?.innerText,files:document.body.innerText.includes('fixture-notes.txt'),scroll:document.querySelector('.chat-scroll').scrollTop},sameComposer:fixtureComposer===document.querySelector('.composer-editor')})" completionHandler:^(id result,NSError *err){
    if(result)[result writeToFile:[self.evidence stringByAppendingPathComponent:@"navigation.json"] atomically:YES encoding:NSUTF8StringEncoding error:nil];
    NSData *timing=[NSJSONSerialization dataWithJSONObject:self.timings options:NSJSONWritingPrettyPrinted error:nil];[timing writeToFile:[self.evidence stringByAppendingPathComponent:@"timings.json"] atomically:YES];
    [self capture];
    [self show:YES];[self.settingsWeb evaluateJavaScript:@"fixtureNavigate('permissions')" completionHandler:nil];
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW,NSEC_PER_SEC),dispatch_get_main_queue(),^{[self capture];
     if(self.autorun)dispatch_after(dispatch_time(DISPATCH_TIME_NOW,NSEC_PER_SEC),dispatch_get_main_queue(),^{[NSApp terminate:nil];});
    });
   }];
  }];}];
 }];
}
- (void)capture {
 BOOL settings=self.settings.visible;WKWebView *web=settings?self.settingsWeb:self.chatWeb;NSString *name=settings?@"settings":@"chat";
 [web takeSnapshotWithConfiguration:nil completionHandler:^(NSImage *image,NSError *error){if(!image)return;NSBitmapImageRep *bitmap=[[NSBitmapImageRep alloc] initWithData:image.TIFFRepresentation];[[bitmap representationUsingType:NSBitmapImageFileTypePNG properties:@{}] writeToFile:[self.evidence stringByAppendingPathComponent:[name stringByAppendingString:@".png"]] atomically:YES];}];
 [web evaluateJavaScript:@"JSON.stringify({text:document.body.innerText,calls:fixtureCalls,overflow:document.documentElement.scrollWidth>innerWidth,composerFeedback:document.querySelectorAll('footer [data-transient-feedback],footer .surface-recovery').length,messageFeedback:document.querySelectorAll('.chat-content [data-transient-feedback]').length,messages:document.querySelectorAll('[data-message-id]').length,draft:document.querySelector('.composer-editor')?.innerText,files:document.querySelectorAll('.draft-file').length})" completionHandler:^(id result,NSError *error){if(result)[result writeToFile:[self.evidence stringByAppendingPathComponent:[name stringByAppendingString:@".json"]] atomically:YES encoding:NSUTF8StringEncoding error:nil];}];
}
- (BOOL)windowShouldClose:(NSWindow *)window {
 WKWebView *web=window==self.settings?self.settingsWeb:self.chatWeb;
 [web evaluateJavaScript:window==self.settings?@"window.dispatchEvent(new Event('settings-close'))":@"window.dispatchEvent(new Event('history-close'))" completionHandler:nil];
 [window orderOut:nil];return NO;
}
@end
int main(int argc,char **argv){@autoreleasepool{if(argc!=3)return 2;NSApplication *app=NSApplication.sharedApplication;[app setActivationPolicy:NSApplicationActivationPolicyRegular];DesktopSettingsPreview *preview=[DesktopSettingsPreview new];preview.url=[NSString stringWithUTF8String:argv[1]];preview.evidence=[NSString stringWithUTF8String:argv[2]];app.delegate=preview;[app run];}return 0;}
