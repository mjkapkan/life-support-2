document.addEventListener('DOMContentLoaded', () => {
    // --- Translation Data ---
    const translations = {
        "en": {
            "language_name": "English", // Added for dropdown button
            "page_title": "Temperature Sensor",
            "current_temperature_title": "Current Temperature",
            "last_updated": "Last updated:",
            "temperature_history_title": "Temperature History",
            "last_hour": "Last hour",
            "today": "Today",
            "last_7_days": "Last 7 days",
            "last_month": "Last month",
            "custom_range_button": "Custom Range",
            "from_label": "From:",
            "to_label": "To:",
            "apply_range_button": "Apply Range",
            "error_fetching_temp": "Failed to fetch current temperature:",
            "error_invalid_temp_data": "Invalid temperature data received.",
            "error_fetching_history": "Failed to fetch history data:"
        },
        "uk": {
            "language_name": "Українська", // Added for dropdown button
            "page_title": "Датчик температури",
            "current_temperature_title": "Поточна температура",
            "last_updated": "Останнє оновлення:",
            "temperature_history_title": "Історія температури",
            "last_hour": "Остання година",
            "today": "Сьогодні",
            "last_7_days": "Останні 7 днів",
            "last_month": "Останній місяць",
            "custom_range_button": "Вибраний діапазон",
            "from_label": "Від:",
            "to_label": "До:",
            "apply_range_button": "Застосувати діапазон",
            "error_fetching_temp": "Не вдалося отримати поточну температуру:",
            "error_invalid_temp_data": "Отримано невірні дані про температуру.",
            "error_fetching_history": "Не вдалося отримати дані історії:"
        },
        "lt": {
            "language_name": "Lietuvių", // Added for dropdown button
            "page_title": "Temperatūros jutiklis",
            "current_temperature_title": "Dabartinė temperatūra",
            "last_updated": "Paskutinį kartą atnaujinta:",
            "temperature_history_title": "Temperatūros istorija",
            "last_hour": "Paskutinė valanda",
            "today": "Šiandien",
            "last_7_days": "Paskutinės 7 dienos",
            "last_month": "Paskutinis mėnuo",
            "custom_range_button": "Pasirinktinis diapazonas",
            "from_label": "Nuo:",
            "to_label": "Iki:",
            "apply_range_button": "Taikyti diapazoną",
            "error_fetching_temp": "Nepavyko gauti dabartinės temperatūros:",
            "error_invalid_temp_data": "Gauti neteisingi temperatūros duomenys.",
            "error_fetching_history": "Nepavyko gauti istorijos duomenų:"
        }
    };

    let currentLanguage = 'en'; // Default language, will be overridden by cookie/browser

    // --- Cookie Management ---
    function setCookie(name, value, days) {
        let expires = "";
        if (days) {
            const date = new Date();
            date.setTime(date.getTime() + (days * 24 * 60 * 60 * 1000));
            expires = "; expires=" + date.toUTCString();
        }
        document.cookie = name + "=" + (value || "") + expires + "; path=/";
    }

    function getCookie(name) {
        const nameEQ = name + "=";
        const ca = document.cookie.split(';');
        for (let i = 0; i < ca.length; i++) {
            let c = ca[i];
            while (c.charAt(0) === ' ') c = c.substring(1, c.length);
            if (c.indexOf(nameEQ) === 0) return c.substring(nameEQ.length, c.length);
        }
        return null;
    }

    // --- Language Application ---
    function applyTranslations() {
        console.log("applyTranslations: Applying translations for language:", currentLanguage);
        const elements = document.querySelectorAll('[data-i18n]');
        console.log("applyTranslations: Found elements with data-i18n:", elements.length);
        elements.forEach(el => {
            const key = el.getAttribute('data-i18n');
            if (translations[currentLanguage] && translations[currentLanguage][key]) {
                if (el.tagName === 'INPUT' && el.type === 'datetime-local') {
                    // Do not translate datetime-local input values, just labels (handled by labels with data-i18n)
                } else if (el.tagName === 'TITLE') {
                    document.title = translations[currentLanguage][key];
                } else {
                    el.textContent = translations[currentLanguage][key];
                }
            } else {
                console.warn("applyTranslations: Translation missing for key:", key, "in language:", currentLanguage);
            }
        });
        // Update the dropdown button text to show the currently selected language's name
        const langDropdownButton = document.getElementById('languageDropdown');
        if (langDropdownButton) {
            langDropdownButton.textContent = translations[currentLanguage] ? translations[currentLanguage]['language_name'] : 'Language';
        }
        // Also update the static 'Last updated:' part if it's there
        // This was previously handled by textContent in lastUpdatedDisplay, but now needs direct handling for the span
        const lastUpdatedSpan = document.querySelector('#lastUpdated span[data-i18n="last_updated"]');
        if (lastUpdatedSpan) {
            lastUpdatedSpan.textContent = translations[currentLanguage] ? translations[currentLanguage]['last_updated'] : 'Last updated:';
        }

    }

    function setLanguage(langCode) {
        console.log("setLanguage: Setting language to:", langCode);
        currentLanguage = langCode;
        setCookie('lang', langCode, 30); // Save preference for 30 days
        applyTranslations();
        fetchAndRenderHistory(); // Re-render history to ensure date display consistency with new language
    }

    // --- Element References (moved inside DOMContentLoaded for scope) ---
    const lastUpdatedTimeSpan = document.getElementById('lastUpdatedTime'); 
    const languageDropdownItems = document.querySelectorAll('.dropdown-item[data-lang]');

    // Helper to format a Date object into 'YYYY-MM-DDTHH:mm' in local time
    function formatLocalDateTime(date) {
        const year = date.getFullYear();
        const month = (date.getMonth() + 1).toString().padStart(2, '0');
        const day = date.getDate().toString().padStart(2, '0');
        const hours = date.getHours().toString().padStart(2, '0');
        const minutes = date.getMinutes().toString().padStart(2, '0');
        return `${year}-${month}-${day}T${hours}:${minutes}`;
    }

    // Chart.js setup (ctx and temperatureChart remain as before)
    const ctx = document.getElementById('temperatureChart').getContext('2d');
    const temperatureChart = new Chart(ctx, {
        type: 'line',
        data: {
            labels: [],
            datasets: [{
                label: '', // Label will be updated by applyTranslations() directly
                data: [],
                borderColor: 'rgb(75, 192, 192)',
                tension: 0.1,
                fill: false
            }]
        },
        options: {
            responsive: true,
            maintainAspectRatio: false,
            scales: {
                x: {
                    type: 'time',
                    time: {
                        unit: 'minute', 
                        parser: 'iso'
                    },
                    adapters: {
                        date: {
                            zone: 'UTC' 
                        }
                    },
                    title: {
                        display: true,
                        text: '' // Text will be updated by applyTranslations() directly
                    }
                },
                y: {
                    title: {
                        display: true,
                        text: '' // Text will be updated by applyTranslations() directly
                    }
                }
            },
            plugins: {
                tooltip: {
                    callbacks: {
                        title: function(context) {
                            return new Date(context[0].parsed.x).toLocaleString(currentLanguage); 
                        }
                    }
                }
            }
        }
    });

    async function fetchTemperature() {
        try {
            const response = await fetch('/api/temperature');
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const data = await response.json();
            if (data && data.error) {
                 throw new Error(data.error);
            }
            if (data && typeof data.temperature === 'number') {
                temperatureDisplay.textContent = data.temperature.toFixed(1);
                lastUpdatedTimeSpan.textContent = `${new Date().toLocaleTimeString(currentLanguage)}`;
                temperatureDisplay.classList.remove('text-danger');
            } else {
                throw new Error('Invalid temperature data received.');
            }
        } catch (error) {
            console.error('Failed to fetch current temperature:', error);
            temperatureDisplay.textContent = 'Err';
            temperatureDisplay.classList.add('text-danger');
            lastUpdatedTimeSpan.textContent = `${new Date().toLocaleTimeString(currentLanguage)} (Error: ${error.message})`; 
        }
    }

    async function fetchAndRenderHistory(fromResolutionButton = false) { 
        let startTime;
        let endTime;
        let apiResolution;
        let chartTimeUnit;

        if (fromResolutionButton) {
            startDateInput.value = '';
            endDateInput.value = '';
        }

        if (startDateInput.value && endDateInput.value) {
            startTime = new Date(startDateInput.value);
            endTime = new Date(endDateInput.value);
            
            const selectedFrontendResolution = document.querySelector('input[name="resolution"]:checked').value;
            switch (selectedFrontendResolution) {
                case 'minute': chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'hour': chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
                case 'day': chartTimeUnit = 'hour'; apiResolution = 'hour'; break;
                case 'month': chartTimeUnit = 'day'; apiResolution = 'day'; break;
                default: chartTimeUnit = 'minute'; apiResolution = 'minute'; break;
            }

        } else {
            const selectedFrontendResolution = document.querySelector('input[name="resolution"]:checked').value;
            endTime = new Date(); 
            startTime = new Date();
            apiResolution = selectedFrontendResolution; 
            chartTimeUnit = 'minute'; 

            switch (selectedFrontendResolution) {
                case 'minute': 
                    startTime.setMinutes(endTime.getMinutes() - 60);
                    chartTimeUnit = 'minute';
                    apiResolution = 'minute'; 
                    break;
                case 'hour': 
                    startTime.setHours(endTime.getHours() - 24);
                    chartTimeUnit = 'minute'; 
                    apiResolution = 'minute'; 
                    break;
                case 'day': 
                    startTime.setDate(endTime.getDate() - 7);
                    chartTimeUnit = 'hour';
                    apiResolution = 'hour'; 
                    break;
                case 'month': 
                    startTime.setMonth(endTime.getMonth() - 1); 
                    chartTimeUnit = 'day';
                    apiResolution = 'day'; 
                    break;
                default: 
                    startTime.setHours(endTime.getHours() - 1);
                    chartTimeUnit = 'minute';
                    apiResolution = 'minute';
            }
            startDateInput.value = formatLocalDateTime(startTime);
            endDateInput.value = formatLocalDateTime(endTime);
        }

        temperatureChart.options.scales.x.time.unit = chartTimeUnit;


        const url = `/api/history?resolution=${apiResolution}&start=${startTime.toISOString()}&end=${endTime.toISOString()}`;

        try {
            const response = await fetch(url);
            if (!response.ok) {
                throw new Error(`HTTP error! status: ${response.status}`);
            }
            const historyData = await response.json();
            
            if (historyData && historyData.error) {
                throw new Error(historyData.error);
            }

            const labels = historyData.map(d => new Date(d.timestamp * 1000)); 
            const data = historyData.map(d => d.temperature);

            temperatureChart.data.labels = labels;
            temperatureChart.data.datasets[0].data = data;
            temperatureChart.update();

        } catch (error) {
            console.error('Failed to fetch history data:', error);
        }
    }

    // --- Initialization on DOMContentLoaded ---
    // Read language from cookie or browser preference
    const storedLang = getCookie('lang');
    const browserLang = navigator.language.split('-')[0]; // e.g., 'en', 'uk', 'lt'

    if (storedLang && translations[storedLang]) {
        currentLanguage = storedLang;
    } else if (translations[browserLang]) {
        currentLanguage = browserLang;
    }

    applyTranslations(); // Apply initial translations

    fetchTemperature();
    fetchAndRenderHistory(); 

    setInterval(fetchTemperature, 10000);
    setInterval(fetchAndRenderHistory, 30000);

    // --- Event Listeners ---
    languageDropdownItems.forEach(item => {
        item.addEventListener('click', (event) => {
            event.preventDefault();
            const lang = event.target.getAttribute('data-lang');
            if (lang) {
                setLanguage(lang);
            }
        });
    });

    resolutionRadios.forEach(radio => {
        radio.addEventListener('change', () => fetchAndRenderHistory(true)); 
    });

    applyDateRangeButton.addEventListener('click', () => fetchAndRenderHistory(false)); 

    // Set initial default date range values on load
    const initialEndTime = new Date();
    const initialStartTime = new Date(initialEndTime);
    initialStartTime.setHours(initialStartTime.getHours() - 1); 
    startDateInput.value = formatLocalDateTime(initialStartTime);
    endDateInput.value = formatLocalDateTime(initialEndTime);
});