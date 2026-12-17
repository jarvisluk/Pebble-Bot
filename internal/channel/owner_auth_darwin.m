//go:build darwin && cgo

#import <Foundation/Foundation.h>
#import <LocalAuthentication/LocalAuthentication.h>
#include <string.h>

static void copy_err_str(NSString *msg, char *buf, size_t buf_len) {
    if (!buf || buf_len == 0) {
        return;
    }
    buf[0] = '\0';
    if (!msg) {
        return;
    }
    const char *utf8 = [msg UTF8String];
    if (!utf8) {
        return;
    }
    strlcpy(buf, utf8, buf_len);
}

// Returns: 0 = authenticated, 1 = user/system cancelled, 2 = policy unavailable, 3 = failed.
int pebble_verify_device_owner_auth(const char *reason, char *err_buf, size_t err_buf_len) {
    if (err_buf && err_buf_len > 0) {
        err_buf[0] = '\0';
    }
    @autoreleasepool {
        LAContext *ctx = [[LAContext alloc] init];
        NSError *canErr = nil;
        if (![ctx canEvaluatePolicy:LAPolicyDeviceOwnerAuthentication error:&canErr]) {
            copy_err_str(canErr.localizedDescription ?: @"LocalAuthentication policy unavailable", err_buf, err_buf_len);
            return 2;
        }
        NSString *nsReason = (reason && reason[0] != '\0')
            ? [NSString stringWithUTF8String:reason]
            : @"Authenticate to authorize Pebble host action";
        if (!nsReason) {
            nsReason = @"Authenticate to authorize Pebble host action";
        }

        __block int result = 3;
        __block NSString *evalMsg = nil;
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);
        [ctx evaluatePolicy:LAPolicyDeviceOwnerAuthentication
            localizedReason:nsReason
                      reply:^(BOOL success, NSError * _Nullable evalErr) {
            if (success) {
                result = 0;
            } else if (evalErr != nil &&
                       (evalErr.code == LAErrorUserCancel ||
                        evalErr.code == LAErrorSystemCancel ||
                        evalErr.code == LAErrorAppCancel)) {
                result = 1;
                evalMsg = evalErr.localizedDescription;
            } else {
                result = 3;
                evalMsg = evalErr.localizedDescription ?: @"authentication failed";
            }
            dispatch_semaphore_signal(sem);
        }];

        dispatch_time_t timeout = dispatch_time(DISPATCH_TIME_NOW, (int64_t)(120 * NSEC_PER_SEC));
        if (dispatch_semaphore_wait(sem, timeout) != 0) {
            [ctx invalidate];
            copy_err_str(@"owner authentication timed out", err_buf, err_buf_len);
            return 1;
        }
        if (result != 0 && evalMsg) {
            copy_err_str(evalMsg, err_buf, err_buf_len);
        }
        return result;
    }
}
