[简体中文](./TODOLIST.md) | **English**

#### v0.0.1

Monitoring features, basic pages, monitor, basic tools, etc.

* \[ok] master login
* \[ok] master email
* \[ok] master designs the "site" entity
* \[ok] Certificate information retrieval, dns scan
* \[ok] IP location retrieval, ipc lookup
* \[ok] tool : get the site's T, D, K, and icon
* \[ok] tool : ip information lookup
* \[ok] tool : dns lookup
* \[ok] tool : Whois lookup
* \[ok] tool : filing lookup
* \[ok] tool : online ping
* \[ok] tool : get certificate
* \[ok] tool : site information retrieval
* \[ok] master add site
* \[ok] master monitored site list
* \[ok] master retrieve site basic information
* \[ok] master delete site monitoring
* \[ok] master scan site Url
* \[ok] master scan site css, js urls
* \[ok] master scan the site's other static resource urls
* \[ok] master periodically scan the site
* \[ok] monitor pulls the monitoring task table once on each startup
* \[ok] monitor site monitoring - Host basics
* \[ok] master monitoring log storage and retrieval
* \[ok] master monitoring point settings
* \[ok] master notification pulls site monitoring points
* \[ok] master delete site monitoring
* \[ok] master add site monitoring changed to add site monitoring by specification
* \[ok] master delete site monitoring changed to delete by specified site
* \[ok] master modify site monitoring configuration by specification
* \[ok] master site-scanned Url
* \[ok] master view log list
* \[ok] master monitoring charts
* \[ok] monitor periodically pulls the site's url
* \[ok] monitor performs the site monitoring point checks
* \[ok] monitor performs random url monitoring for the site
* \[ok] master gets monitor online status
* \[ok] master monitor list
* \[ok] monitor get ip environment address
* \[ok] monitor get system information
* \[ok] master homepage prompt when no monitor is deployed
* \[ok] master monitor information display
* \[ok] master stores all site monitoring logs
* \[ok] master analyzes monitoring logs and generates alerts
* \[ok] master sends alert email notifications
* \[ok] master alert information list API
* \[ok] master alert information list count API, API for retrieval by specified site
* \[ok] master alert information list, add navigation
* \[ok] master homepage alert information
* \[ok] master monitoring list alert information
* \[ok] master alert message deletion and clearing
* \[ok] master homepage site list view alert messages
* \[ok] v0.0.1 testing
* \[ok] v0.0.1 bug fixing
* \[ok] v0.0.1 git release  2023-10-31

#### v0.0.2

Mainly developing the Requester (请求器) feature, referencing postman  apiPost

* \[ok] master requester entity design
* \[ok] user agent list
* \[ok] master global toggle for email notifications
* \[ok] master navigation bar quick request
* \[ok] master requester page design
* \[ok] master requester page design: several Body interface designs
* \[ok] master requester interaction design
* \[ok] master global Header related APIs

#### v0.0.3

Mainly optimization and bug fixing

* \[ok] Improve code readability
* \[ok] Code review and optimization
* \[ok] UI optimization - Dashboard (面板)
* \[ok] UI optimization - monitor
* \[ok] UI optimization - monitoring alerts
* \[ok] UI optimization - request debugging
* \[ok] UI optimization - tools
* \[ok] Interaction logic optimization
* \[Optimization] dashboard data loads very slowly
* \[ok] Bug fixing

#### v0.0.4

* \[ok] Docker deployment support
* \[ok] master includes a built-in monitor, so monitoring works even when no detector is deployed
* \[ok] Usage documentation optimization
* \[ok] Site editing page and interaction optimization
* \[ok] Alert information interaction optimization
* \[ok] Improve monitoring accuracy and tune monitoring dimensions
* \[ok] Manual testing and bug fixing



\## v0.0.5

* \[ok] Add AI test coverage
* \[ok] Complete AI evaluation optimization, p0, p1, p2
* \[ok] Improve code readability: add comments, streamline redundant methods, optimize overly long methods
* \[ok] Online tools (在线工具) IP location has stopped working and needs refactoring
* \[ok] Online tools DNS lookup has stopped working and needs refactoring
* \[ok] Implement API testing
* \[ok] Implement stress testing
* \[ok] Implement penetration testing
* \[ok] Online tools IPC filing has stopped working and needs refactoring
* \[ok] Add Webhook notifications (global + site-level; alert/recovery events POST JSON)
* \[ok] Iterate on the requester:  specify monitor requests, request records, CRUD for saved requests
* \[ok] Manual testing and AI testing
* \[ok] Bug fixing



\## v0.0.6

* \[ok] Collected urls support deletion, and a button is added to re-collect; clicking it shows a collecting state
* \[ok] Error in the stress test; the error log information can now be viewed
* \[ok] Penetration testing supports exporting test results
* \[ok] Fix stress tests affecting site monitoring while running
* \[ok] New online tool (在线工具): tcp|udp port scan (supports specifying a monitor to execute)
* \[ok] New online tool: half-open scan (TCP SYN) (supports specifying a monitor to execute)
* \[ok] New online tool: MAC address scan (supports specifying a monitor to execute)
* \[ok] Manual testing and AI testing
* \[ok] Bug fixing



\## v0.0.7

* \[ok] Stress tests and penetration tests support probe execution; you can select (multi-select) and schedule several to execute according to built-in rules
* \[ok] UI adjustment: move the online tools (在线工具) sidebar outside
* \[ok]Startup jitter / noise suppression, confirm N consecutive times to suppress jitter
* \[ok]Body keyword alert
* \[ok]Move the certificate check feature to a prominent position in site monitoring
* \[ok]Inspection report export and daily summary viewing
* \[ok] New online tool: ICMP scan (supports specifying a monitor to execute)
* \[ok] New online tool: WWW service scan (supports specifying a monitor to execute)
* \[ok] Manual testing and AI testing
* \[ok] Bug fixing



\## v0.0.8

* \[ok] Optimize UDP reporting: drop when the queue is full + master has no graceful shutdown
* \[ok] Optimize email/Webhook sending: dropped on failure, no retry, no delivery status
* \[ok] Optimize reconciliation between probe nodes and master
* \[ok] Optimize time semantics for probes across time zones
* \[ok] Subdomain discovery tool (online APIs, brute-force enumeration, DNS resolution, crawler Scraping (fetching))
* \[ok] Subdomain discovery P1-A: one-click batch add results to monitoring, diff of historical tasks under the same root domain, monitored site data automatically used as seeds
* \[ok] Subdomain discovery P1-B: permutations/combinations and recursive multi-level, certificate SAN feedback discovery, custom dictionary management
* \[ok] Subdomain discovery P1-C: IP location/lightweight attribution scoring, subdomain takeover detection, ignore/annotate results
* \[ok] Add CC stress test rehearsal feature (low intensity, browser-like requests, auto-stop when interception is triggered; the entry is below penetration testing)
* \[ok] Embed the nmap tool (service version/OS fingerprint/NSE, local machine or probe, multi-probe sharding)
* \[ok] Add CC attack stress test rehearsal feature (this feature is intended for rehearsal, not as an attack method)
* \[ok] Penetration testing should include SQL injection (SQLi) and cross-site scripting (XSS)
* \[ok] Manual testing and AI testing
* \[ok] Bug fixing





\## v0.1.1   Major release: the core foundational features are complete, next we go deeper into real-world practice

* \[] Test more, summarize more; iterative requirements are listed below
* \[] Add external link detection to the site analysis tool
* \[] Add dead link detection to the site analysis tool
* \[] Add in-depth site analysis to the site analysis tool
* \[] Add SSR mining to the site analysis tool
* \[] Add SEO analysis to the site analysis tool
* \[] Penetration testing - Black box penetration
* \[] Penetration testing - vulnerability scanning
* \[] Penetration testing - network protocol and live host discovery
* \[] Penetration testing - http packet attack methods
* \[] Penetration testing - device fingerprint detection
* \[] Manual testing and AI testing
* \[] Bug fixing

