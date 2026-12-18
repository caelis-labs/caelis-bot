#ifndef BOT_BUBBLE_LAYOUT_H
#define BOT_BUBBLE_LAYOUT_H
#include <math.h>

typedef struct {
    double x,y,width,height,maxHeight,tailX;
    const char *placement;
} BotBubbleLayout;

// AppKit points. Choose the anchor from pet/screen geometry alone, never from
// the requested height: growing on hover must contain the collapsed rectangle.
static inline BotBubbleLayout bot_bubble_layout(double px,double py,double pw,double ph,
    double sx,double sy,double sw,double sh,double requested) {
    double left=sx+8,right=sx+sw-8,bottom=sy+8,top=sy+sh-8;
    double width=fmin(360,fmax(1,right-left));
    double center=px+pw/2;
    double x=fmax(left,fmin(center-width/2,right-width));
    double anchor=py+ph+8;
    int above=top-anchor>=160;
    const char *placement="above";
    if(!above) {
        anchor=fmin(top,fmax(bottom+68,py+ph));
        if(px-width-8>=left) {
            placement="side-left";
            x=px-width-8;
        } else if(px+pw+8+width<=right) {
            placement="side-right";
            x=px+pw+8;
        } else if(py-8>=bottom+68) {
            placement="below";
            anchor=py-8;
        } else {
            // No free side on this display. Retain a usable scroll region.
            placement="side-left";
            x=left;
        }
    }
    double available=above ? top-anchor : anchor-bottom;
    double limit=floor(fmin(480,fmin(sh*.55,fmax(1,available))));
    double height=fmin(fmax(68,requested),limit);
    double tail=fmax(28,fmin(width-28,center-x));
    BotBubbleLayout result={x,above?anchor:anchor-height,width,height,limit,tail,placement};
    return result;
}
#endif
