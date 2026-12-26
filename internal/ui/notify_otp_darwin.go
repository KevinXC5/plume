//go:build darwin

package ui

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

const (
	plumeOTPCategoryID   = "plume.category.otp"
	plumeOTPCopyActionID = "plume.action.copy_otp"
	plumeOTPUserInfoKey  = "plume_otp_code"

	darwinNSUTF8Encoding       = 4
	darwinNotifyAuthOptions    = 1<<0 | 1<<1 | 1<<2 // badge | sound | alert
	darwinNotifyPresentOptions = 1<<1 | 1<<3 | 1<<4 // sound | list | banner
)

var (
	otpNotifyOnce      sync.Once
	otpNotifyReady     atomic.Bool
	otpNotifyAuthAsked atomic.Bool
	otpNotifyMu        sync.Mutex
	otpNotifyPrevDel   objc.ID
	otpNotifyDelegate  objc.ID
	otpNotifyOnCopied  func(code string)
)

// installPlatformOTPNotificationSupport 在 macOS 原生 UNUserNotificationCenter 上注册带「复制验证码」动作的分类，
// 并包装转发 mygo 已挂载的通知委托，使得用户点击动作按钮时后台静默复制且不抢占当前浏览器焦点。
func installPlatformOTPNotificationSupport(onCopied func(code string)) {
	otpNotifyMu.Lock()
	otpNotifyOnCopied = onCopied
	otpNotifyMu.Unlock()

	if !mygo.NotificationsSupported() {
		return
	}

	otpNotifyOnce.Do(func() {
		clsCenter := objc.GetClass("UNUserNotificationCenter")
		clsAction := objc.GetClass("UNNotificationAction")
		clsCategory := objc.GetClass("UNNotificationCategory")
		clsArray := objc.GetClass("NSArray")
		clsSet := objc.GetClass("NSSet")
		if clsCenter == 0 || clsAction == 0 || clsCategory == 0 || clsArray == 0 || clsSet == 0 {
			return
		}

		pool := pushDarwinAutoreleasePool()
		defer popDarwinAutoreleasePool(pool)

		center := objc.ID(clsCenter).Send(objc.RegisterName("currentNotificationCenter"))
		if center == 0 {
			return
		}

		// 注册不激活前台（options=0）的「复制验证码」通知动作
		action := objc.ID(clsAction).Send(
			objc.RegisterName("actionWithIdentifier:title:options:"),
			makeNSString(plumeOTPCopyActionID),
			makeNSString("复制验证码"),
			uintptr(0),
		)
		if action == 0 {
			return
		}
		actions := objc.ID(clsArray).Send(objc.RegisterName("arrayWithObject:"), action)
		emptyArr := objc.ID(clsArray).Send(objc.RegisterName("array"))
		category := objc.ID(clsCategory).Send(
			objc.RegisterName("categoryWithIdentifier:actions:intentIdentifiers:options:"),
			makeNSString(plumeOTPCategoryID),
			actions,
			emptyArr,
			uintptr(0),
		)
		if category == 0 {
			return
		}
		catSet := objc.ID(clsSet).Send(objc.RegisterName("setWithObject:"), category)
		center.Send(objc.RegisterName("setNotificationCategories:"), catSet)

		// 保留 mygo 原有委托以便转发所有非复制动作的回调
		prev := center.Send(objc.RegisterName("delegate"))
		if prev != 0 {
			prev.Send(objc.RegisterName("retain"))
		}

		selWillPresent := objc.RegisterName("userNotificationCenter:willPresentNotification:withCompletionHandler:")
		selDidReceive := objc.RegisterName("userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:")
		selResponds := objc.RegisterName("respondsToSelector:")
		selActionIdentifier := objc.RegisterName("actionIdentifier")
		selNotification := objc.RegisterName("notification")
		selRequest := objc.RegisterName("request")
		selContent := objc.RegisterName("content")
		selUserInfo := objc.RegisterName("userInfo")
		selObjectForKey := objc.RegisterName("objectForKey:")

		var protos []*objc.Protocol
		if p := objc.GetProtocol("UNUserNotificationCenterDelegate"); p != nil {
			protos = append(protos, p)
		}

		delCls, err := objc.RegisterClass(
			"PlumeOTPNotificationDelegate",
			objc.GetClass("NSObject"),
			protos,
			nil,
			[]objc.MethodDef{
				{
					Cmd: selWillPresent,
					Fn: func(_ objc.ID, _ objc.SEL, ctr, notif objc.ID, handler uintptr) {
						otpNotifyMu.Lock()
						p := otpNotifyPrevDel
						otpNotifyMu.Unlock()
						if p != 0 && byte(p.Send(selResponds, selWillPresent)) != 0 {
							p.Send(selWillPresent, ctr, notif, handler)
							return
						}
						callDarwinBlock(handler, darwinNotifyPresentOptions)
					},
				},
				{
					Cmd: selDidReceive,
					Fn: func(_ objc.ID, _ objc.SEL, ctr, resp objc.ID, handler uintptr) {
						pool := pushDarwinAutoreleasePool()
						actionID := goStringFromNSString(resp.Send(selActionIdentifier))
						if actionID == plumeOTPCopyActionID {
							var code string
							if notif := resp.Send(selNotification); notif != 0 {
								if req := notif.Send(selRequest); req != 0 {
									if content := req.Send(selContent); content != 0 {
										if info := content.Send(selUserInfo); info != 0 {
											if val := info.Send(selObjectForKey, makeNSString(plumeOTPUserInfoKey)); val != 0 {
												code = strings.TrimSpace(goStringFromNSString(val))
											}
										}
									}
								}
							}
							popDarwinAutoreleasePool(pool)
							callDarwinBlock(handler)
							if code != "" {
								mygo.RunOnMain(func() {
									mygo.Clipboard.WriteText(code)
									showCopiedHUD("已复制验证码", code)
									otpNotifyMu.Lock()
									fn := otpNotifyOnCopied
									otpNotifyMu.Unlock()
									if fn != nil {
										fn(code)
									}
								})
							}
							return
						}
						popDarwinAutoreleasePool(pool)

						otpNotifyMu.Lock()
						p := otpNotifyPrevDel
						otpNotifyMu.Unlock()
						if p != 0 && byte(p.Send(selResponds, selDidReceive)) != 0 {
							p.Send(selDidReceive, ctr, resp, handler)
							return
						}
						callDarwinBlock(handler)
					},
				},
			},
		)
		if err != nil || delCls == 0 {
			log.Printf("[notify] 注册 macOS 验证码通知代理失败: %v", err)
			return
		}

		delObj := objc.ID(delCls).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
		if delObj == 0 {
			return
		}

		otpNotifyMu.Lock()
		otpNotifyPrevDel = prev
		otpNotifyDelegate = delObj
		otpNotifyMu.Unlock()

		center.Send(objc.RegisterName("setDelegate:"), delObj)
		otpNotifyReady.Store(true)
	})
}

// sendPlatformOTPNotification 通过 macOS 原生 UNUserNotificationCenter 投递附带「复制验证码」按钮的系统通知。
// 若运行环境不支持或未挂载验证码分类，返回 handled=false 交由通用 mygo.NewNotification 兜底发送。
func sendPlatformOTPNotification(id, title, subtitle, body, group, otpCode string, silent bool) (bool, error) {
	otpCode = strings.TrimSpace(otpCode)
	if otpCode == "" || !otpNotifyReady.Load() || !mygo.NotificationsSupported() {
		return false, nil
	}

	errCh := make(chan error, 1)
	mygo.RunOnMain(func() {
		clsCenter := objc.GetClass("UNUserNotificationCenter")
		clsContent := objc.GetClass("UNMutableNotificationContent")
		clsReq := objc.GetClass("UNNotificationRequest")
		clsDict := objc.GetClass("NSDictionary")
		if clsCenter == 0 || clsContent == 0 || clsReq == 0 || clsDict == 0 {
			errCh <- fmt.Errorf("UserNotifications 框架不可用")
			return
		}

		submit := func() {
			pool := pushDarwinAutoreleasePool()
			defer popDarwinAutoreleasePool(pool)

			center := objc.ID(clsCenter).Send(objc.RegisterName("currentNotificationCenter"))
			content := objc.ID(clsContent).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
			content.Send(objc.RegisterName("autorelease"))

			content.Send(objc.RegisterName("setTitle:"), makeNSString(title))
			if subtitle != "" {
				content.Send(objc.RegisterName("setSubtitle:"), makeNSString(subtitle))
			}
			content.Send(objc.RegisterName("setBody:"), makeNSString(body))
			content.Send(objc.RegisterName("setCategoryIdentifier:"), makeNSString(plumeOTPCategoryID))
			if group != "" {
				content.Send(objc.RegisterName("setThreadIdentifier:"), makeNSString(group))
			}
			if !silent {
				if clsSound := objc.GetClass("UNNotificationSound"); clsSound != 0 {
					snd := objc.ID(clsSound).Send(objc.RegisterName("defaultSound"))
					content.Send(objc.RegisterName("setSound:"), snd)
				}
			}
			info := objc.ID(clsDict).Send(
				objc.RegisterName("dictionaryWithObject:forKey:"),
				makeNSString(otpCode),
				makeNSString(plumeOTPUserInfoKey),
			)
			content.Send(objc.RegisterName("setUserInfo:"), info)

			req := objc.ID(clsReq).Send(
				objc.RegisterName("requestWithIdentifier:content:trigger:"),
				makeNSString(id),
				content,
				objc.ID(0),
			)
			var addBlk objc.Block
			addBlk = objc.NewBlock(func(_ objc.Block, nsErr objc.ID) {
				var resErr error
				if nsErr != 0 {
					p := pushDarwinAutoreleasePool()
					desc := goStringFromNSString(nsErr.Send(objc.RegisterName("localizedDescription")))
					popDarwinAutoreleasePool(p)
					if desc != "" {
						resErr = fmt.Errorf("%s", desc)
					} else {
						resErr = fmt.Errorf("发送系统验证码通知失败")
					}
				}
				select {
				case errCh <- resErr:
				default:
				}
				mygo.RunOnMain(func() { addBlk.Release() })
			})
			center.Send(objc.RegisterName("addNotificationRequest:withCompletionHandler:"), req, uintptr(addBlk))
		}

		if otpNotifyAuthAsked.Load() {
			submit()
			return
		}

		pool := pushDarwinAutoreleasePool()
		center := objc.ID(clsCenter).Send(objc.RegisterName("currentNotificationCenter"))
		var authBlk objc.Block
		authBlk = objc.NewBlock(func(_ objc.Block, _ bool, _ objc.ID) {
			mygo.RunOnMain(func() {
				otpNotifyAuthAsked.Store(true)
				authBlk.Release()
				submit()
			})
		})
		center.Send(
			objc.RegisterName("requestAuthorizationWithOptions:completionHandler:"),
			uintptr(darwinNotifyAuthOptions),
			uintptr(authBlk),
		)
		popDarwinAutoreleasePool(pool)
	})

	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case err := <-errCh:
		return true, err
	case <-timer.C:
		return true, fmt.Errorf("发送系统验证码通知超时")
	}
}

func pushDarwinAutoreleasePool() objc.ID {
	cls := objc.GetClass("NSAutoreleasePool")
	if cls == 0 {
		return 0
	}
	return objc.ID(cls).Send(objc.RegisterName("alloc")).Send(objc.RegisterName("init"))
}

func popDarwinAutoreleasePool(pool objc.ID) {
	if pool != 0 {
		pool.Send(objc.RegisterName("drain"))
	}
}

func goStringFromNSString(str objc.ID) string {
	if str == 0 {
		return ""
	}
	p := uintptr(str.Send(objc.RegisterName("UTF8String")))
	if p == 0 {
		return ""
	}
	n := int(str.Send(objc.RegisterName("lengthOfBytesUsingEncoding:"), uintptr(darwinNSUTF8Encoding)))
	if n <= 0 {
		return ""
	}
	return string(unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), n))
}

func callDarwinBlock(block uintptr, args ...uintptr) {
	if block == 0 {
		return
	}
	lit := *(**[3]uintptr)(unsafe.Pointer(&block))
	var a [8]uintptr
	a[0] = block
	n := copy(a[1:], args)
	purego.SyscallN(lit[2], a[:n+1]...)
}
