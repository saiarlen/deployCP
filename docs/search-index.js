const guides = [
 [
  "Install on a VPS",
  "Install DeployCP on your own VPS",
  "install.html"
 ],
 [
  "Install on a VPS",
  "Choose a server",
  "install.html#latest-install"
 ],
 [
  "Install on a VPS",
  "Set the provider firewall",
  "install.html#network"
 ],
 [
  "Install on a VPS",
  "Connect from your computer",
  "install.html#connect"
 ],
 [
  "Install on a VPS",
  "Copy the install command",
  "install.html#pinned-install"
 ],
 [
  "Install on a VPS",
  "Watch the installation",
  "install.html#what-happens"
 ],
 [
  "Install on a VPS",
  "Create the first administrator",
  "install.html#post-install"
 ],
 [
  "Install on a VPS",
  "Check the installation",
  "install.html#verify"
 ],
 [
  "Install on a VPS",
  "Already running DeployCP?",
  "install.html#update-flow"
 ],
 [
  "Your first website",
  "Publish a website on your VPS",
  "platforms.html"
 ],
 [
  "Your first website",
  "Point a domain to the server",
  "platforms.html#dns"
 ],
 [
  "Your first website",
  "Create a platform",
  "platforms.html#create"
 ],
 [
  "Your first website",
  "Publish a static page",
  "platforms.html#static"
 ],
 [
  "Your first website",
  "Add aliases and HTTPS",
  "platforms.html#ssl"
 ],
 [
  "Your first website",
  "Install WordPress with MariaDB",
  "platforms.html#wordpress"
 ],
 [
  "Your first website",
  "Maintenance, migration and deletion",
  "platforms.html#lifecycle"
 ],
 [
  "Native runtimes",
  "Run PHP, Node.js, Python and Go",
  "runtimes.html"
 ],
 [
  "Native runtimes",
  "Install and assign versions",
  "runtimes.html#versions"
 ],
 [
  "Native runtimes",
  "Node.js example",
  "runtimes.html#node"
 ],
 [
  "Native runtimes",
  "Python with Gunicorn",
  "runtimes.html#python"
 ],
 [
  "Native runtimes",
  "Go and other binaries",
  "runtimes.html#go"
 ],
 [
  "Native runtimes",
  "Ports, variables and service controls",
  "runtimes.html#service"
 ],
 [
  "Native runtimes",
  "PHP-FPM and uploads",
  "runtimes.html#php"
 ],
 [
  "Docker & Compose",
  "Deploy Docker Compose on a VPS",
  "docker.html"
 ],
 [
  "Docker & Compose",
  "Enable the engine",
  "docker.html#engine"
 ],
 [
  "Docker & Compose",
  "Run a small Compose project",
  "docker.html#first"
 ],
 [
  "Docker & Compose",
  "Choose the correct source",
  "docker.html#source"
 ],
 [
  "Docker & Compose",
  "Connect Python to PostgreSQL",
  "docker.html#database"
 ],
 [
  "Docker & Compose",
  "Monitor containers and databases",
  "docker.html#containers"
 ],
 [
  "Docker & Compose",
  "Reach a private database over SSH",
  "docker.html#relay"
 ],
 [
  "Docker & Compose",
  "Inspect deployment and service logs",
  "docker.html#logs"
 ],
 [
  "Docker & Compose",
  "Protect volumes and roll back",
  "docker.html#recovery"
 ],
 [
  "Platform tools",
  "Manage files, databases and jobs",
  "operations.html"
 ],
 [
  "Platform tools",
  "File Manager and Code Editor",
  "operations.html#platform-scope"
 ],
 [
  "Platform tools",
  "Git deploy and runtime changes",
  "operations.html#runtime"
 ],
 [
  "Platform tools",
  "Nginx and Varnish Cache",
  "operations.html#web-edge"
 ],
 [
  "Platform tools",
  "Databases and Redis",
  "operations.html#services-data"
 ],
 [
  "Platform tools",
  "Cron jobs and timezone",
  "operations.html#cron"
 ],
 [
  "Platform tools",
  "Health, alerts and repair",
  "operations.html#health"
 ],
 [
  "Platform tools",
  "Find and export requests",
  "operations.html#logs-cleanup"
 ],
 [
  "Dashboard & settings",
  "Manage your server and team",
  "panel.html"
 ],
 [
  "Dashboard & settings",
  "Read the dashboard",
  "panel.html#dashboard"
 ],
 [
  "Dashboard & settings",
  "Search and find work",
  "panel.html#navigation"
 ],
 [
  "Dashboard & settings",
  "General settings and branding",
  "panel.html#general"
 ],
 [
  "Dashboard & settings",
  "Users and profile",
  "panel.html#users"
 ],
 [
  "Dashboard & settings",
  "Services, versions and packages",
  "panel.html#services"
 ],
 [
  "Dashboard & settings",
  "Activity, ports and updates",
  "panel.html#activity"
 ],
 [
  "Security & access",
  "Secure the panel and hosted apps",
  "security.html"
 ],
 [
  "Security & access",
  "How the host is divided",
  "security.html#boundaries"
 ],
 [
  "Security & access",
  "Protect administrator sign-in",
  "security.html#identity"
 ],
 [
  "Security & access",
  "Choose the right access control",
  "security.html#firewall"
 ],
 [
  "Security & access",
  "Restrict an individual site",
  "security.html#site"
 ],
 [
  "Security & access",
  "SSH, forwarding and FTPS",
  "security.html#ssh"
 ],
 [
  "Security & access",
  "Before accepting traffic",
  "security.html#checklist"
 ],
 [
  "Backups & updates",
  "Back up, restore and upgrade",
  "recovery.html"
 ],
 [
  "Backups & updates",
  "Choose what to protect",
  "recovery.html#scope"
 ],
 [
  "Backups & updates",
  "Restore a platform",
  "recovery.html#site"
 ],
 [
  "Backups & updates",
  "Protect the entire server",
  "recovery.html#server"
 ],
 [
  "Backups & updates",
  "Install a signed update",
  "recovery.html#updates"
 ],
 [
  "Backups & updates",
  "If an update stops",
  "recovery.html#rollback"
 ],
 [
  "Troubleshooting",
  "Troubleshoot DeployCP",
  "troubleshooting.html"
 ],
 [
  "Troubleshooting",
  "Check the host",
  "troubleshooting.html#verify"
 ],
 [
  "Troubleshooting",
  "The panel won’t open",
  "troubleshooting.html#service-health"
 ],
 [
  "Troubleshooting",
  "A website returns an error",
  "troubleshooting.html#common-failures"
 ],
 [
  "Troubleshooting",
  "HTTPS or renewal failed",
  "troubleshooting.html#tls"
 ],
 [
  "Troubleshooting",
  "Docker still shows old code",
  "troubleshooting.html#docker"
 ],
 [
  "Troubleshooting",
  "SSH refused a forwarded connection",
  "troubleshooting.html#ssh"
 ],
 [
  "Troubleshooting",
  "Preview repairs",
  "troubleshooting.html#reconcile"
 ],
 [
  "Troubleshooting",
  "Escalate with useful evidence",
  "troubleshooting.html#recovery-order"
 ],
 [
  "Contribute",
  "Help build DeployCP",
  "community.html"
 ],
 [
  "Contribute",
  "Choose a contribution",
  "community.html#start"
 ],
 [
  "Contribute",
  "Send a pull request",
  "community.html#code"
 ],
 [
  "Contribute",
  "Support the project",
  "community.html#support"
 ]
];
