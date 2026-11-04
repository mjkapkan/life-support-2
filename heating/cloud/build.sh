#!/bin/sh
# Builds the remote page into cloud/public: the controller's own page, with
# remote.js answering its API requests from Firestore. Deploy with
#   firebase deploy --project <your-project-id> --only hosting,firestore:rules
set -e
cd "$(dirname "$0")"
if [ ! -f project.json ]; then
	echo "cloud/project.json is missing: copy project.example.json and fill in your Firebase project's values (see Remote access in the README)" >&2
	exit 1
fi
rm -rf public
mkdir public
cp remote.js public/
printf 'window.firebaseConfig = %s;\n' "$(cat project.json)" >public/config.js
sdk=https://www.gstatic.com/firebasejs/10.14.1
sed -e "s|^<script>\$|<script src=\"$sdk/firebase-app-compat.js\"></script>\n<script src=\"$sdk/firebase-auth-compat.js\"></script>\n<script src=\"$sdk/firebase-firestore-compat.js\"></script>\n<script src=\"config.js\"></script>\n<script src=\"remote.js\"></script>\n<script>|" \
	-e 's|<title>Heating</title>|<title>Heating (remote)</title>|' ../ui/index.html >public/index.html
grep -q 'remote.js' public/index.html
ls -l public
