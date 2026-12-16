//go:build darwin && cgo

#import <AppKit/AppKit.h>
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>
#include "clipboard_darwin.h"
int64_t bh_clipboard_change_count(void) {
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) {
            return -1;
        }
        return (int64_t)[pb changeCount];
    }
}
int bh_clipboard_get_text(size_t max_bytes, char **out_buf, size_t *out_len) {
    if (!out_buf || !out_len) {
        return -1;
    }
    *out_buf = NULL;
    *out_len = 0;
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) {
            return -1;
        }
        NSString *str = [pb stringForType:NSPasteboardTypeString];
        if (!str || [str length] == 0) {
            return 0;
        }
        NSData *utf8 = [str dataUsingEncoding:NSUTF8StringEncoding];
        if (!utf8 || [utf8 length] == 0) {
            return 0;
        }
        const unsigned char *raw = (const unsigned char *)[utf8 bytes];
        size_t len = (size_t)[utf8 length];
        if (max_bytes > 0 && len > max_bytes) {
            len = max_bytes;
            while (len > 0 && (raw[len] & 0xC0) == 0x80) {
                len--;
            }
        }
        char *buf = (char *)malloc(len + 1);
        if (!buf) {
            return -1;
        }
        memcpy(buf, raw, len);
        buf[len] = '\0';
        *out_buf = buf;
        *out_len = len;
        return 0;
    }
}
int bh_clipboard_set_text(const char *data, size_t len) {
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) {
            return -1;
        }
        NSString *str = @"";
        if (data && len > 0) {
            str = [[NSString alloc] initWithBytes:data length:len encoding:NSUTF8StringEncoding];
            if (!str) {
                return -1;
            }
        }
        [pb clearContents];
        BOOL ok = [pb setString:str forType:NSPasteboardTypeString];
        return ok ? 0 : -1;
    }
}
int bh_clipboard_get_png(size_t max_bytes, unsigned char **out_buf, size_t *out_len) {
    if (!out_buf || !out_len) {
        return -1;
    }
    *out_buf = NULL;
    *out_len = 0;
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) {
            return -1;
        }
        NSData *pngData = [pb dataForType:NSPasteboardTypePNG];
        if (!pngData || [pngData length] == 0) {
            NSData *tiffData = [pb dataForType:NSPasteboardTypeTIFF];
            if (tiffData && [tiffData length] > 0) {
                NSBitmapImageRep *rep = [NSBitmapImageRep imageRepWithData:tiffData];
                if (rep) {
                    pngData = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
                }
            }
        }
        if (!pngData || [pngData length] == 0) {
            return 0;
        }
        size_t len = (size_t)[pngData length];
        if (max_bytes > 0 && len > max_bytes) {
            return -2;
        }
        unsigned char *buf = (unsigned char *)malloc(len);
        if (!buf) {
            return -1;
        }
        memcpy(buf, [pngData bytes], len);
        *out_buf = buf;
        *out_len = len;
        return 0;
    }
}
int bh_clipboard_set_png(const unsigned char *data, size_t len) {
    if (!data || len == 0) {
        return -1;
    }
    @autoreleasepool {
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        if (!pb) {
            return -1;
        }
        NSData *pngData = [NSData dataWithBytes:data length:len];
        if (!pngData) {
            return -1;
        }
        [pb clearContents];
        BOOL ok = [pb setData:pngData forType:NSPasteboardTypePNG];
        return ok ? 0 : -1;
    }
}
