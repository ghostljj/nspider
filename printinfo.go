package nspider

import (
	"fmt"
	"strconv"
)

// 本文件为 Response 的细粒度调试打印族（移植自老项目 printInfo.go）。
// 用于人工排查：打印请求/响应头、Set-Cookie、CookieJar、状态码等。

// PrintInfo 打印全部调试信息（请求头、响应头、Set-Cookie、URL、状态码、CookieJar）。
func (res *Response) PrintInfo() {
	res.PrintReqHeader("")
	res.PrintResHeader("")
	res.PrintResSetCookie()
	res.PrintReqUrl()
	res.PrintReqPostData()
	res.PrintResUrl()
	res.PrintStatusCode()
	res.PrintCookies(res.GetResUrl())
}

// PrintReqHeader 打印请求头。key 为空打印全部，否则只打印指定头。
func (res *Response) PrintReqHeader(key string) {
	if res.reqHeader == nil {
		println2("-------- Req Header: (nil)")
		return
	}
	if key == "" {
		println2("-------- Req 请求 Header | GetReqHeader() map[string][]string")
		for k, v := range res.reqHeader {
			println2("--------          " + k + " : " + fmt.Sprint(v))
		}
		println2("------------------------------------------------------")
	} else {
		println2("-------- Req Header " + key + " ==> (" + res.reqHeader.Get(key) + ") End")
	}
}

// PrintResHeader 打印响应头。key 为空打印全部，否则只打印指定头。
func (res *Response) PrintResHeader(key string) {
	if res.resHeader == nil {
		println2("-------- Res Header: (nil)")
		return
	}
	if key == "" {
		println2("-------- Res 响应 Header | GetResHeader() map[string][]string")
		for k, v := range res.resHeader {
			println2("--------          " + k + " : " + fmt.Sprint(v))
		}
		println2("------------------------------------------------------")
	} else {
		println2("-------- Res Header " + key + " ==> (" + res.resHeader.Get(key) + ") End")
	}
}

// PrintResSetCookie 打印本次响应的 Set-Cookie 列表。
func (res *Response) PrintResSetCookie() {
	println2("-------- Res 响应 Set-Cookie | GetResCookies() []*http.Cookie")
	for _, c := range res.resCookies {
		if c != nil {
			println2("--------          " + c.Name + "=" + c.Value + " (Path=" + c.Path + " Domain=" + c.Domain + ")")
		}
	}
	println2("------------------------------------------------------")
}

// PrintReqUrl 打印请求 URL。
func (res *Response) PrintReqUrl() {
	println2("-------- Req Url 请求 URL ==> (" + res.reqUrl + ") End")
}

// PrintResUrl 打印重定向后的最终 URL。
func (res *Response) PrintResUrl() {
	println2("-------- Res Url 最后 响应 URL ==> (" + res.resUrl + ") End")
}

// PrintReqPostData 打印请求体内容（超 12KB 不记录，输出为空）。
func (res *Response) PrintReqPostData() {
	println2("-------- Req PostData ==> ( " + res.reqPostData + " )")
}

// PrintStatusCode 打印响应状态码。
func (res *Response) PrintStatusCode() {
	println2("-------- Res StatusCode ==> " + strconv.Itoa(res.statusCode))
}

// PrintCookies 打印 CookieJar 中指定 URL 的全部 Cookie。
func (res *Response) PrintCookies(strUrl string) {
	println2("-------- 全局 CookieJar ==> From(" + strUrl + ")")
	if res.sp == nil || res.sp.cookieJar == nil {
		println2("------------------------------------------------------")
		return
	}
	for k, v := range res.sp.GetCookiesMap(strUrl) {
		println2("--------          " + k + " : " + v)
	}
	println2("------------------------------------------------------")
}

// println2 简单输出。
func println2(s string) {
	fmt.Println(s)
}
