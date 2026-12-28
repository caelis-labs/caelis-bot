// Standalone test executable. No app identifiers, production data stores or bridge.
#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>
#import <libproc.h>
@interface Probe:NSObject<WKScriptMessageHandler>
@property WKWebView *view;
@property NSPanel *panel;
@property double peak;
@property double latency;
@property BOOL busy;
@end
@implementation Probe
-(void)userContentController:(WKUserContentController*)c didReceiveScriptMessage:(WKScriptMessage*)m {
 puts([[NSString stringWithFormat:@"%@ rss=%.1f roundtrip=%.1f",m.body,self.peak,self.latency] UTF8String]);fflush(stdout);
 self.latency=0;
 if([m.body isEqual:@"done"])[NSApp terminate:nil];
}
-(void)sample:(NSTimer*)timer {
 // Test-only WebContent PID. Keep this diagnostic outside the shipped binary.
 if([self.view respondsToSelector:NSSelectorFromString(@"_webProcessIdentifier")]){
  pid_t pid=[[self.view valueForKey:@"_webProcessIdentifier"] intValue];
  struct proc_taskinfo info;
  if(pid>0&&proc_pidinfo(pid,PROC_PIDTASKINFO,0,&info,sizeof info)==sizeof info)
   self.peak=MAX(self.peak,info.pti_resident_size/1048576.);
 }
 if(self.busy)return;
 self.busy=YES;
 double start=NSProcessInfo.processInfo.systemUptime;
 [self.view evaluateJavaScript:@"window.pulse?.()" completionHandler:^(id result,NSError *error){
  self.busy=NO;if(![result isEqual:@"active"])return;self.latency=MAX(self.latency,1000*(NSProcessInfo.processInfo.systemUptime-start));
 }];
}
@end
int main(int argc,char **argv){@autoreleasepool{
 [NSApplication sharedApplication];[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
 Probe *probe=[Probe new];
 WKWebViewConfiguration *config=[WKWebViewConfiguration new];
 config.websiteDataStore=WKWebsiteDataStore.nonPersistentDataStore;
 [config.userContentController addScriptMessageHandler:probe name:@"measure"];
 NSRect bounds=NSMakeRect(30,70,420,360);
 probe.panel=[[NSPanel alloc] initWithContentRect:bounds styleMask:NSWindowStyleMaskNonactivatingPanel|NSWindowStyleMaskBorderless backing:NSBackingStoreBuffered defer:NO];
 probe.panel.hidesOnDeactivate=NO;
 probe.view=[[WKWebView alloc] initWithFrame:probe.panel.contentView.bounds configuration:config];
 [probe.panel.contentView addSubview:probe.view];[probe.panel orderFrontRegardless];
 [probe.view loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:[NSString stringWithUTF8String:argv[1]]]]];
 [NSTimer scheduledTimerWithTimeInterval:.02 target:probe selector:@selector(sample:) userInfo:nil repeats:YES];
 dispatch_after(dispatch_time(DISPATCH_TIME_NOW,45*NSEC_PER_SEC),dispatch_get_main_queue(),^{exit(2);});
 [NSApp run];
}}
